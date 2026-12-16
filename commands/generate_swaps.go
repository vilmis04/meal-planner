package commands

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"

	"go.laravel.com/console"

	"app/dataapi"
	"app/planning"
	"app/services"
	"app/swaps"
)

const (
	// Two pairs at a time keeps within Gemini's free rate limits.
	swapGenerationConcurrency = 2
	// storage/ is the one folder the app may write to in its container.
	defaultSwapReportPath = "storage/app/swap-review.md"
)

// GenerateSwaps makes the protein swaps (D2) and their translations (X1c): for every recipe and each diet it conflicts
// with, the Lithuanian swap is generated once and then translated once into every other language, both stored. Pairs
// already stored are read, not asked for again, so a run only pays for what is missing. The app never calls the AI
// for a swap: until this has run, a pair without a swap shows "not ready" and an untranslated one shows in
// Lithuanian. Run it after a deploy that adds recipes or changes their ingredients or the swap prompt, and after
// rejecting swaps. It writes a review report and fails when any pair is still without a swap or a translation.
type GenerateSwaps struct {
	isDryRun   bool
	recipeID   string
	diet       string
	reportPath string
}

func (*GenerateSwaps) Name() string { return "swaps:generate" }
func (*GenerateSwaps) Description() string {
	return "Generate the missing protein swaps and their translations with Gemini"
}

func (g *GenerateSwaps) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&g.isDryRun, "dry-run", false, "List the pairs, their stored status and languages; call nothing")
	flags.StringVar(&g.recipeID, "recipe", "", "Only the recipe with this `id`")
	flags.StringVar(&g.diet, "diet", "", "Only this `diet`")
	flags.StringVar(&g.reportPath, "report", defaultSwapReportPath, "The `path` to write the review report to")
}

type swapRecipeRow struct {
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	MainProteins []planning.Protein `json:"main_proteins"`
	CaloriesKcal *float64           `json:"calories_kcal"`
}

type swapPair struct {
	recipe swapRecipeRow
	diet   planning.Diet
}

func (g *GenerateSwaps) Run(ctx context.Context, c *console.Console) error {
	if g.diet != "" && !slices.Contains(planning.Diets, planning.Diet(g.diet)) {
		return fmt.Errorf("--diet must be one of %v", planning.Diets)
	}

	recipes, err := g.loadRecipes(ctx)
	if err != nil {
		return err
	}
	pairs := g.pairsFor(recipes)

	if g.isDryRun {
		return listPairs(ctx, c, pairs)
	}

	gemini := services.From(ctx).Gemini
	if !gemini.IsConfigured() {
		return errors.New("GEMINI_API_KEY is not set (see .env.example)")
	}
	service := &swaps.Service{Store: swaps.DatabaseStore{}, AI: gemini}

	outcomes := make([]swaps.PairOutcome, len(pairs))
	work := make(chan int)
	var group sync.WaitGroup
	var firstError error
	var errorOnce sync.Once
	for range min(swapGenerationConcurrency, len(pairs)) {
		group.Go(func() {
			for index := range work {
				outcome, err := generatePair(ctx, service, pairs[index])
				if err != nil {
					errorOnce.Do(func() { firstError = err })
					outcome = swaps.PairOutcome{RecipeName: pairs[index].recipe.Name, Diet: pairs[index].diet,
						Generate: swaps.GenerateResult{Status: swaps.GenerateUnavailable}}
					c.Error(fmt.Sprintf("%s / %s: %v", pairs[index].recipe.Name, pairs[index].diet, err))
				}
				outcomes[index] = outcome
				c.Line(describeOutcome(outcome))
			}
		})
	}
	for index := range pairs {
		work <- index
	}
	close(work)
	group.Wait()

	if err := os.WriteFile(g.reportPath, []byte(swaps.BuildReport(outcomes)), 0o644); err != nil {
		return err
	}

	readyCount, untranslatedCount := 0, 0
	for _, outcome := range outcomes {
		if outcome.Generate.Status == swaps.GenerateReady {
			readyCount++
		}
		if !outcome.IsFullyTranslated() {
			untranslatedCount++
		}
	}
	c.Info(fmt.Sprintf("%d/%d pairs have a swap, %d not fully translated; review in %s",
		readyCount, len(outcomes), untranslatedCount, g.reportPath))

	if firstError != nil {
		return firstError
	}
	if readyCount < len(outcomes) || untranslatedCount > 0 {
		return errors.New("some pairs are still without a swap or a translation")
	}

	return nil
}

func (g *GenerateSwaps) loadRecipes(ctx context.Context) ([]swapRecipeRow, error) {
	query := dataapi.Query{
		Table:  "recipes",
		Select: "id, name, main_proteins, calories_kcal",
		Order:  []dataapi.Order{{Column: "name", Ascending: true}, {Column: "id", Ascending: true}},
	}
	if g.recipeID != "" {
		query.Filters = []dataapi.Filter{equalsFilter("id", g.recipeID)}
	}

	recipes, err := dataapi.Read[[]swapRecipeRow](ctx, "", query)
	if err != nil {
		return nil, fmt.Errorf("loading recipes: %w", err)
	}

	return recipes, nil
}

func (g *GenerateSwaps) pairsFor(recipes []swapRecipeRow) []swapPair {
	var pairs []swapPair
	for _, recipe := range recipes {
		for _, diet := range swaps.ConflictingDiets(recipe.MainProteins) {
			if g.diet == "" || string(diet) == g.diet {
				pairs = append(pairs, swapPair{recipe: recipe, diet: diet})
			}
		}
	}

	return pairs
}

// listPairs prints each pair's stored status and the languages it is stored in: "ready (en, lt)".
func listPairs(ctx context.Context, c *console.Console, pairs []swapPair) error {
	type storedStatus struct {
		RecipeID     string `json:"recipe_id"`
		Diet         string `json:"diet"`
		Status       string `json:"status"`
		Translations []struct {
			Locale string `json:"locale"`
		} `json:"recipe_protein_swap_translations"`
	}
	rows, err := dataapi.Read[[]storedStatus](ctx, "", dataapi.Query{
		Table:   "recipe_protein_swaps",
		Select:  "recipe_id, diet, status, recipe_protein_swap_translations(locale)",
		Filters: []dataapi.Filter{equalsFilter("locale", swaps.DefaultLocale)},
	})
	if err != nil {
		return fmt.Errorf("loading stored swaps: %w", err)
	}

	statuses := make(map[string]string, len(rows))
	for _, row := range rows {
		locales := make([]string, 0, len(row.Translations))
		for _, translation := range row.Translations {
			locales = append(locales, translation.Locale)
		}
		slices.Sort(locales)
		statuses[row.RecipeID+"/"+row.Diet] = fmt.Sprintf("%s (%s)", row.Status, strings.Join(locales, ", "))
	}

	for _, pair := range pairs {
		status, isStored := statuses[pair.recipe.ID+"/"+string(pair.diet)]
		if !isStored {
			status = "missing"
		}
		c.Line(fmt.Sprintf("%-8s %-10s %s (%s)", status, pair.diet, pair.recipe.Name, pair.recipe.ID))
	}
	c.Line(fmt.Sprintf("%d pairs", len(pairs)))

	return nil
}

func generatePair(ctx context.Context, service *swaps.Service, pair swapPair) (swaps.PairOutcome, error) {
	outcome := swaps.PairOutcome{RecipeName: pair.recipe.Name, RecipeCaloriesKcal: pair.recipe.CaloriesKcal, Diet: pair.diet}
	generated, err := service.Generate(ctx, pair.recipe.ID, pair.diet)
	if err != nil {
		return outcome, err
	}
	outcome.Generate = generated
	if generated.Status != swaps.GenerateReady {
		return outcome, nil
	}

	for _, locale := range swaps.TranslationLocales {
		translated, err := service.Translate(ctx, pair.recipe.ID, pair.diet, locale)
		if err != nil {
			return outcome, err
		}
		outcome.Translations = append(outcome.Translations, swaps.LocaleOutcome{Locale: locale, Result: translated})
	}

	// Read back as the app reads it, with every language now stored.
	status, view, err := swaps.Read(ctx, pair.recipe.ID, pair.diet)
	if err != nil {
		return outcome, err
	}
	if status == swaps.StatusReady {
		outcome.View = view
	}

	return outcome, nil
}

func describeOutcome(outcome swaps.PairOutcome) string {
	description := string(outcome.Generate.Status)
	if outcome.Generate.Generated {
		description += " (generated)"
	}
	for _, translated := range outcome.Translations {
		description += fmt.Sprintf(", %s %s", translated.Locale, translated.Result.Status)
	}

	return fmt.Sprintf("%s: %s / %s", description, outcome.RecipeName, outcome.Diet)
}

func equalsFilter(column, value string) dataapi.Filter {
	encoded, _ := json.Marshal(value)

	return dataapi.Filter{Column: column, Operator: "eq", Value: encoded}
}
