package swaps

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"app/planning"
)

// The rules for asking the AI to replace the proteins a diet excludes, and for checking its answer before anything is
// stored. Ported from the TypeScript (shared/utils/proteinSwap.ts before the move to Go); no database or network, so they are tested on their own.

const (
	// claimTimeToLive: a pending claim older than this belongs to a run that died; claim_recipe_protein_swap() uses
	// the same.
	claimTimeToLive = 2 * time.Minute

	// As recipe_protein_swap_items_item_length and recipe_protein_swaps_note_length (and their translations).
	maxItemLength = 120
	maxNoteLength = 300

	maxAmount = 999_999.99 // numeric(8, 2)
	// A replacement may use at most this many times the original amount in the same unit.
	maxAmountFactor          = 3
	nutritionMinFactor       = 0.5
	nutritionMaxFactor       = 1.5
	maxKcalWithoutOriginal   = 2000
	toTasteAmountInPrompt    = "pagal skonį (to taste)"
	unknownNutritionInPrompt = "unknown"
)

// TranslationLocales are the languages a swap is translated into after it is generated in DefaultLocale.
var TranslationLocales = []string{"en"}

var retryDelays = []time.Duration{5 * time.Minute, time.Hour, 24 * time.Hour}

var proteinLabels = map[planning.Protein]string{
	"egg_dairy":  "kiaušiniai ir pieno produktai (eggs and dairy)",
	"plant":      "augaliniai baltymai (plant protein: tofu, soy, legumes, plant-based mince)",
	"fish":       "žuvis ir jūros gėrybės (fish and seafood)",
	"poultry":    "paukštiena (poultry)",
	"pork":       "kiauliena (pork)",
	"beef":       "jautiena (beef)",
	"other_meat": "kita mėsa (lamb, game, offal)",
}

// proteinStems name a protein in Lithuanian and English. A replacement whose name contains a stem of a protein the
// diet excludes is rejected even if the model labelled it allowed: a second line of defence. Plant-based imitations
// ("augalinė vištiena", "vegan chicken") are exempt when labelled plant. A slice keeps the order the TypeScript
// object had, so the protein named in an error is the same.
var proteinStems = []struct {
	protein planning.Protein
	stems   []string
}{
	{"fish", []string{"žuv", "lašiš", "tuno", "tunas", "menk", "krevet", "lydek", "upėtak", "silk", "fish", "salmon", "tuna", "cod", "shrimp", "prawn", "trout"}},
	{"poultry", []string{"vištien", "kalakut", "paukštien", "antien", "chicken", "turkey", "duck"}},
	{"pork", []string{"kiaul", "kump", "šonin", "bekon", "pork", "ham", "bacon"}},
	{"beef", []string{"jautien", "veršien", "beef", "veal"}},
	{"other_meat", []string{"ėrien", "avien", "elnien", "kepen", "lamb", "mutton", "venison", "liver"}},
}

var plantMarkers = []string{"augalin", "vegan", "veget", "soj", "plant-based", "plant based", "tofu", "seitan"}

// GenerationRecipe is a recipe as the generator reads it: its lines, main proteins and nutrition per serving.
type GenerationRecipe struct {
	Recipe
	CaloriesKcal  *float64 `json:"calories_kcal"`
	Carbohydrates *float64 `json:"carbohydrates"`
	Protein       *float64 `json:"protein"`
	Fat           *float64 `json:"fat"`
}

// ValidatedItem is one replaced line of a swap that passed validation.
type ValidatedItem struct {
	RecipeIngredientID string
	Position           int
	OriginalProtein    planning.Protein
	Item               string
	Amount             *float64
	Unit               *string
	ReplacementProtein planning.Protein
}

// ValidatedSwap is an AI answer that passed validation, ready to store.
type ValidatedSwap struct {
	Items     []ValidatedItem
	Note      *string
	Nutrition *ValidatedNutrition
}

type ValidatedNutrition struct {
	CaloriesKcal  float64
	Carbohydrates float64
	Protein       float64
	Fat           float64
}

type cacheAction string

const (
	cacheHit         cacheAction = "hit"
	cacheWait        cacheAction = "wait"
	cacheUnavailable cacheAction = "unavailable"
	cacheGenerate    cacheAction = "generate"
)

// storedState is what the cache rule reads of a stored swap.
type storedState struct {
	Status        string
	SourceHash    *string
	PromptVersion *int
	ClaimedAt     *time.Time
	RetryAfter    *time.Time
}

// ConflictingDiets are the diets a recipe does not fit, strictest first. Empty for a recipe every diet allows.
func ConflictingDiets(mainProteins []planning.Protein) []planning.Diet {
	var conflicting []planning.Diet
	for _, diet := range planning.Diets {
		if !planning.IsRecipeCompatible(diet, mainProteins) {
			conflicting = append(conflicting, diet)
		}
	}

	return conflicting
}

// BuildPrompt is the prompt for one recipe and diet. Only recipe text goes in (no user data). previousErrors are the
// validation errors of the last answer, so the model can correct itself on a retry.
func BuildPrompt(recipe GenerationRecipe, diet planning.Diet, previousErrors []string) string {
	excluded := excludedProteins(diet, recipe.MainProteins)
	excludedLabels := make([]string, 0, len(excluded))
	for _, protein := range excluded {
		excludedLabels = append(excludedLabels, proteinLabels[protein])
	}
	allowedLabels := []string{}
	for _, protein := range planning.AllowedProteins(diet) {
		allowedLabels = append(allowedLabels, fmt.Sprintf("%s = %s", protein, proteinLabels[protein]))
	}
	mainProteins := make([]string, 0, len(recipe.MainProteins))
	for _, protein := range recipe.MainProteins {
		mainProteins = append(mainProteins, string(protein))
	}

	lines := []string{
		"You adapt recipes for a meal planner. Answer with JSON only, matching the given schema.",
		"",
		"Recipe: " + recipe.Name,
		"Ingredients (position. name: amount unit):",
	}
	for _, ingredient := range recipe.Ingredients {
		lines = append(lines, formatIngredient(ingredient))
	}
	lines = append(lines,
		"",
		"Main proteins of the recipe: "+strings.Join(mainProteins, ", "),
		fmt.Sprintf("Diet: %s. The diet does NOT allow: %s.", diet, strings.Join(excludedLabels, "; ")),
		fmt.Sprintf("Allowed protein groups: %s.", strings.Join(allowedLabels, "; ")),
		"",
		"Task:",
		"- Replace every ingredient that contains a protein the diet does not allow, and nothing else.",
		"- For each replaced ingredient give its position, original_protein (one of the excluded groups), the",
		"  replacement item name in Lithuanian, the amount and unit, and replacement_protein (an allowed group).",
		"- Keep the amount protein-equivalent and practical; use the recipe's units (g, ml, vnt.) where possible.",
		"  Amount and unit are both null only for a to-taste item.",
		"- Prefer the closest allowed protein, e.g. chicken to white fish for a fish diet; cold cuts to halloumi or",
		"  other cheese, beef mince to plant-based mince, chicken to soy chunks or tofu for a vegetarian diet.",
		"  Guidance from the recipe book: 100 g vištienos = 100 g baltos žuvies; 100 g jautienos = 100 g lašišos.",
		"- note: one short cooking tip in Lithuanian for the replacement (max 300 characters), or null.",
		"- nutrition: your estimate for one serving of the whole swapped recipe (calories_kcal, carbohydrates,",
		"  protein, fat in grams). The original per serving: "+formatNutrition(recipe)+".",
	)

	return appendPreviousErrors(lines, previousErrors)
}

// ValidateSwap checks an AI answer for a recipe and diet. Errors are short sentences the model can act on when it is
// asked again. Nutrition never fails the swap: an implausible estimate is dropped instead.
func ValidateSwap(recipe GenerationRecipe, diet planning.Diet, raw json.RawMessage) (ValidatedSwap, []string) {
	response, errors := parseSwapResponse(raw)
	if len(errors) > 0 {
		return ValidatedSwap{}, errors
	}

	excluded := excludedProteins(diet, recipe.MainProteins)
	seen := map[int]bool{}
	items := []ValidatedItem{}

	for _, answer := range response.Swaps {
		label := fmt.Sprintf("position %d", answer.Position)
		index := slices.IndexFunc(recipe.Ingredients, func(ingredient Ingredient) bool { return ingredient.Position == answer.Position })
		if index < 0 {
			errors = append(errors, label+": the recipe has no ingredient at this position")
			continue
		}
		if seen[answer.Position] {
			errors = append(errors, label+": replaced more than once")
			continue
		}
		seen[answer.Position] = true
		ingredient := recipe.Ingredients[index]

		if !slices.Contains(excluded, answer.OriginalProtein) {
			errors = append(errors, fmt.Sprintf("%s: original_protein must be one the diet excludes (%s), not %s",
				label, joinProteins(excluded), answer.OriginalProtein))
		}
		if !isProteinAllowed(diet, answer.ReplacementProtein) {
			errors = append(errors, fmt.Sprintf("%s: replacement_protein %s is not allowed by the %s diet",
				label, answer.ReplacementProtein, diet))
		}

		item := strings.TrimSpace(answer.Item)
		if length := utf8.RuneCountInString(item); length == 0 || length > maxItemLength {
			errors = append(errors, fmt.Sprintf("%s: item must be 1 to %d characters", label, maxItemLength))
		} else if named := namedExcludedProtein(item, diet, answer.ReplacementProtein); named != "" {
			errors = append(errors, fmt.Sprintf("%s: %q reads as %s, which the %s diet excludes", label, item, named, diet))
		}

		unit := trimmedOrNil(answer.Unit)
		switch {
		case (answer.Amount == nil) != (unit == nil):
			errors = append(errors, label+": amount and unit must both be set, or both be null for a to-taste item")
		case answer.Amount != nil && (*answer.Amount <= 0 || *answer.Amount > maxAmount):
			errors = append(errors, label+": amount must be above 0")
		case answer.Amount != nil && ingredient.Amount != nil && ingredient.Unit != nil && *ingredient.Unit == *unit &&
			*answer.Amount > *ingredient.Amount*maxAmountFactor:
			errors = append(errors, fmt.Sprintf("%s: %s %s is more than %dx the original amount",
				label, formatNumber(*answer.Amount), *unit, maxAmountFactor))
		}

		var amount *float64
		if answer.Amount != nil {
			rounded := roundToCents(*answer.Amount)
			amount = &rounded
		}
		items = append(items, ValidatedItem{
			RecipeIngredientID: ingredient.ID,
			Position:           answer.Position,
			OriginalProtein:    answer.OriginalProtein,
			Item:               item,
			Amount:             amount,
			Unit:               unit,
			ReplacementProtein: answer.ReplacementProtein,
		})
	}

	var missing []planning.Protein
	for _, protein := range excluded {
		if !slices.ContainsFunc(items, func(item ValidatedItem) bool { return item.OriginalProtein == protein }) {
			missing = append(missing, protein)
		}
	}
	if len(missing) > 0 {
		errors = append(errors, "every excluded protein needs a replacement; missing: "+joinProteins(missing))
	}
	if len(errors) == 0 && !planning.IsRecipeCompatible(diet, swappedProteins(recipe.MainProteins, items)) {
		errors = append(errors, fmt.Sprintf("the swapped recipe still does not fit the %s diet", diet))
	}

	note := trimmedOrNil(response.Note)
	if note != nil && utf8.RuneCountInString(*note) > maxNoteLength {
		errors = append(errors, fmt.Sprintf("note must be at most %d characters", maxNoteLength))
	}

	if len(errors) > 0 {
		return ValidatedSwap{}, errors
	}

	slices.SortStableFunc(items, func(a, b ValidatedItem) int { return a.Position - b.Position })

	return ValidatedSwap{Items: items, Note: note, Nutrition: plausibleNutrition(response.Nutrition, recipe)}, nil
}

// nextRetryAfter is when a pair that has now failed `attempts` times may be tried again: 5 min, 1 h, then daily.
func nextRetryAfter(attempts int, now time.Time) time.Time {
	index := min(max(attempts, 1), len(retryDelays)) - 1

	return now.Add(retryDelays[index])
}

// decideFromCache is what a run does with the stored row of its pair. It mirrors claim_recipe_protein_swap():
// "generate" means try to claim; the claim decides atomically if two runs race.
func decideFromCache(stored *storedState, sourceHash string, now time.Time) cacheAction {
	if stored == nil {
		return cacheGenerate
	}

	switch stored.Status {
	case "ready":
		if stored.SourceHash != nil && *stored.SourceHash == sourceHash && stored.PromptVersion != nil && *stored.PromptVersion == PromptVersion {
			return cacheHit
		}
	case "pending":
		if stored.ClaimedAt != nil && now.Sub(*stored.ClaimedAt) < claimTimeToLive {
			return cacheWait
		}
	case "failed":
		if stored.RetryAfter != nil && stored.RetryAfter.After(now) {
			return cacheUnavailable
		}
	}

	return cacheGenerate
}

type swapResponse struct {
	Swaps     []answeredSwap
	Note      *string
	Nutrition *answeredNutrition
}

type answeredSwap struct {
	Position           int
	OriginalProtein    planning.Protein
	Item               string
	Amount             *float64
	Unit               *string
	ReplacementProtein planning.Protein
}

type answeredNutrition struct {
	CaloriesKcal  *float64 `json:"calories_kcal"`
	Carbohydrates *float64 `json:"carbohydrates"`
	Protein       *float64 `json:"protein"`
	Fat           *float64 `json:"fat"`
}

// parseSwapResponse reads the answer's shape (swapResponseSchema), with errors the model can act on.
func parseSwapResponse(raw json.RawMessage) (swapResponse, []string) {
	var answer struct {
		Swaps []struct {
			Position           json.Number `json:"position"`
			OriginalProtein    string      `json:"original_protein"`
			Item               *string     `json:"item"`
			Amount             *float64    `json:"amount"`
			Unit               *string     `json:"unit"`
			ReplacementProtein string      `json:"replacement_protein"`
		} `json:"swaps"`
		Note      *string            `json:"note"`
		Nutrition *answeredNutrition `json:"nutrition"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return swapResponse{}, []string{"answer: " + err.Error()}
	}
	if len(answer.Swaps) == 0 {
		return swapResponse{}, []string{"swaps: give at least one replacement"}
	}

	response := swapResponse{Note: answer.Note, Nutrition: answer.Nutrition}
	var errors []string
	for index, swap := range answer.Swaps {
		label := fmt.Sprintf("swaps.%d", index)
		position, err := swap.Position.Int64()
		if err != nil {
			errors = append(errors, label+".position: expected an integer")
		}
		if swap.Item == nil {
			errors = append(errors, label+".item: expected a string")
		}
		if !slices.Contains(planning.Proteins, planning.Protein(swap.OriginalProtein)) {
			errors = append(errors, fmt.Sprintf("%s.original_protein: expected one of %s", label, joinProteins(planning.Proteins)))
		}
		if !slices.Contains(planning.Proteins, planning.Protein(swap.ReplacementProtein)) {
			errors = append(errors, fmt.Sprintf("%s.replacement_protein: expected one of %s", label, joinProteins(planning.Proteins)))
		}
		if len(errors) > 0 {
			continue
		}
		response.Swaps = append(response.Swaps, answeredSwap{
			Position:           int(position),
			OriginalProtein:    planning.Protein(swap.OriginalProtein),
			Item:               *swap.Item,
			Amount:             swap.Amount,
			Unit:               swap.Unit,
			ReplacementProtein: planning.Protein(swap.ReplacementProtein),
		})
	}

	return response, errors
}

func excludedProteins(diet planning.Diet, mainProteins []planning.Protein) []planning.Protein {
	var excluded []planning.Protein
	for _, protein := range mainProteins {
		if !isProteinAllowed(diet, protein) {
			excluded = append(excluded, protein)
		}
	}

	return excluded
}

// swappedProteins are the proteins the recipe has after the swap: the replaced ones go, the replacements come in.
func swappedProteins(mainProteins []planning.Protein, items []ValidatedItem) []planning.Protein {
	var result []planning.Protein
	for _, protein := range mainProteins {
		if !slices.ContainsFunc(items, func(item ValidatedItem) bool { return item.OriginalProtein == protein }) && !slices.Contains(result, protein) {
			result = append(result, protein)
		}
	}
	for _, item := range items {
		if !slices.Contains(result, item.ReplacementProtein) {
			result = append(result, item.ReplacementProtein)
		}
	}

	return result
}

func isProteinAllowed(diet planning.Diet, protein planning.Protein) bool {
	return slices.Contains(planning.AllowedProteins(diet), protein)
}

// namedExcludedProtein is the excluded protein a replacement's name reads as, or "". Translations are checked too.
func namedExcludedProtein(item string, diet planning.Diet, replacementProtein planning.Protein) planning.Protein {
	name := strings.ToLower(item)
	if replacementProtein == "plant" && slices.ContainsFunc(plantMarkers, func(marker string) bool { return strings.Contains(name, marker) }) {
		return ""
	}
	for _, entry := range proteinStems {
		if !isProteinAllowed(diet, entry.protein) && slices.ContainsFunc(entry.stems, func(stem string) bool { return strings.Contains(name, stem) }) {
			return entry.protein
		}
	}

	return ""
}

func plausibleNutrition(raw *answeredNutrition, recipe GenerationRecipe) *ValidatedNutrition {
	if raw == nil {
		return nil
	}
	for _, value := range []*float64{raw.CaloriesKcal, raw.Carbohydrates, raw.Protein, raw.Fat} {
		if value == nil || *value < 0 || *value > maxAmount {
			return nil
		}
	}

	kcal := *raw.CaloriesKcal
	if recipe.CaloriesKcal != nil {
		if kcal < *recipe.CaloriesKcal*nutritionMinFactor || kcal > *recipe.CaloriesKcal*nutritionMaxFactor {
			return nil
		}
	} else if kcal > maxKcalWithoutOriginal {
		return nil
	}

	return &ValidatedNutrition{
		CaloriesKcal:  roundToCents(kcal),
		Carbohydrates: roundToCents(*raw.Carbohydrates),
		Protein:       roundToCents(*raw.Protein),
		Fat:           roundToCents(*raw.Fat),
	}
}

func formatIngredient(ingredient Ingredient) string {
	amount := toTasteAmountInPrompt
	if ingredient.Amount != nil {
		amount = formatNumber(*ingredient.Amount) + " " + stringOr(ingredient.Unit, "")
	}

	return fmt.Sprintf("%d. %s: %s", ingredient.Position, ingredient.Item, amount)
}

func formatNutrition(recipe GenerationRecipe) string {
	return fmt.Sprintf("%s kcal, carbohydrates %s g, protein %s g, fat %s g",
		formatOptionalNumber(recipe.CaloriesKcal), formatOptionalNumber(recipe.Carbohydrates),
		formatOptionalNumber(recipe.Protein), formatOptionalNumber(recipe.Fat))
}

func formatOptionalNumber(value *float64) string {
	if value == nil {
		return unknownNutritionInPrompt
	}

	return formatNumber(*value)
}

// formatNumber writes a number as JavaScript's String() does for the values recipes hold: 150, 1.5, 0.25, 1000000.
func formatNumber(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func appendPreviousErrors(lines, previousErrors []string) string {
	if len(previousErrors) > 0 {
		lines = append(lines, "", "Your previous answer was rejected. Fix these problems:")
		for _, previous := range previousErrors {
			lines = append(lines, "- "+previous)
		}
	}

	return strings.Join(lines, "\n")
}

func joinProteins(proteins []planning.Protein) string {
	names := make([]string, 0, len(proteins))
	for _, protein := range proteins {
		names = append(names, string(protein))
	}

	return strings.Join(names, ", ")
}

func trimmedOrNil(value *string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil
	}

	return &trimmed
}

func stringOr(value *string, fallback string) string {
	if value == nil {
		return fallback
	}

	return *value
}

func roundToCents(value float64) float64 {
	return math.Round(value*100) / 100
}
