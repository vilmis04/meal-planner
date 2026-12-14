// Package swaps reads the stored protein swap that makes a recipe fit a diet, and makes it. Viewing never calls the AI:
// a swap is ready, made from the recipe's current ingredients, or it is missing until `./app swaps:generate` makes it
// (Service, commands/generate_swaps.go).
package swaps

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"app/dataapi"
	"app/planning"
)

type Status string

const (
	StatusReady     Status = "ready"
	StatusMissing   Status = "missing"
	StatusNotNeeded Status = "not-needed"
	StatusNotFound  Status = "not-found"
)

const (
	// PromptVersion is the version of the prompt stored swaps were made with; a swap of another one is stale.
	PromptVersion = 1
	// DefaultLocale is the language a swap is generated in; translations are stored beside it.
	DefaultLocale = "lt"

	recipeColumns = "id, name, main_proteins, calories_kcal, carbohydrates, protein, fat, recipe_ingredients(id, position, item, amount, unit)"
	swapColumns   = "status, source_hash, prompt_version, note, calories_kcal, carbohydrates, protein, fat, generated_at, " +
		"recipe_protein_swap_translations(locale, note), " +
		"recipe_protein_swap_items(recipe_ingredient_id, item, amount, unit, replacement_protein, recipe_protein_swap_item_translations(locale, item))"
	// javaScriptISOLayout is Date.prototype.toISOString(): UTC with milliseconds.
	javaScriptISOLayout = "2006-01-02T15:04:05.000Z"
)

// Ingredient is one line of the recipe a swap replaces lines of.
type Ingredient struct {
	ID       string   `json:"id"`
	Position int      `json:"position"`
	Item     string   `json:"item"`
	Amount   *float64 `json:"amount"`
	Unit     *string  `json:"unit"`
}

type Recipe struct {
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	MainProteins []planning.Protein `json:"main_proteins"`
	Ingredients  []Ingredient       `json:"recipe_ingredients"`
}

type Nutrition struct {
	CaloriesKcal  float64  `json:"caloriesKcal"`
	Carbohydrates *float64 `json:"carbohydrates"`
	Protein       *float64 `json:"protein"`
	Fat           *float64 `json:"fat"`
}

type NoteText struct {
	Locale string  `json:"locale"`
	Note   *string `json:"note"`
}

type ItemText struct {
	Locale string `json:"locale"`
	Item   string `json:"item"`
}

type OriginalLine struct {
	Item   string   `json:"item"`
	Amount *float64 `json:"amount"`
	Unit   *string  `json:"unit"`
}

type ViewItem struct {
	Position           int              `json:"position"`
	Original           OriginalLine     `json:"original"`
	Item               string           `json:"item"`
	Texts              []ItemText       `json:"texts"`
	Amount             *float64         `json:"amount"`
	Unit               *string          `json:"unit"`
	ReplacementProtein planning.Protein `json:"replacementProtein"`
}

// View is the swap as the recipe page shows it, with its text in every language it is stored in.
type View struct {
	RecipeID             string        `json:"recipeId"`
	Diet                 planning.Diet `json:"diet"`
	Locale               string        `json:"locale"`
	Note                 *string       `json:"note"`
	Notes                []NoteText    `json:"notes"`
	Nutrition            *Nutrition    `json:"nutrition"`
	NutritionApproximate bool          `json:"nutritionApproximate"`
	GeneratedAt          string        `json:"generatedAt"`
	Items                []ViewItem    `json:"items"`
}

type storedSwap struct {
	Status        string       `json:"status"`
	SourceHash    *string      `json:"source_hash"`
	PromptVersion *int         `json:"prompt_version"`
	Note          *string      `json:"note"`
	CaloriesKcal  *float64     `json:"calories_kcal"`
	Carbohydrates *float64     `json:"carbohydrates"`
	Protein       *float64     `json:"protein"`
	Fat           *float64     `json:"fat"`
	GeneratedAt   *string      `json:"generated_at"`
	Translations  []NoteText   `json:"recipe_protein_swap_translations"`
	Items         []storedItem `json:"recipe_protein_swap_items"`
}

type storedItem struct {
	RecipeIngredientID string           `json:"recipe_ingredient_id"`
	Item               string           `json:"item"`
	Amount             *float64         `json:"amount"`
	Unit               *string          `json:"unit"`
	ReplacementProtein planning.Protein `json:"replacement_protein"`
	Texts              []ItemText       `json:"recipe_protein_swap_item_translations"`
}

// Read answers the stored swap of a recipe for a diet. Swaps are read as the service role, as the Nuxt server did.
func Read(ctx context.Context, recipeID string, diet planning.Diet) (Status, *View, error) {
	recipe, err := dataapi.Read[*Recipe](ctx, "", dataapi.Query{
		Table: "recipes", Select: recipeColumns, Single: "maybe",
		Filters: []dataapi.Filter{equals("id", recipeID)},
	})
	if err != nil {
		return "", nil, fmt.Errorf("loading recipe %s: %w", recipeID, err)
	}
	if recipe == nil {
		return StatusNotFound, nil, nil
	}
	slices.SortStableFunc(recipe.Ingredients, func(a, b Ingredient) int { return a.Position - b.Position })
	if planning.IsRecipeCompatible(diet, recipe.MainProteins) {
		return StatusNotNeeded, nil, nil
	}

	stored, err := dataapi.Read[*storedSwap](ctx, "", dataapi.Query{
		Table: "recipe_protein_swaps", Select: swapColumns, Single: "maybe",
		Filters: []dataapi.Filter{equals("recipe_id", recipeID), equals("diet", string(diet)), equals("locale", DefaultLocale)},
	})
	if err != nil {
		return "", nil, fmt.Errorf("loading the swap of %s for %s: %w", recipeID, diet, err)
	}
	if !isFresh(stored, SourceHash(*recipe)) {
		return StatusMissing, nil, nil
	}

	view, err := viewOf(*recipe, diet, *stored)
	if err != nil {
		return "", nil, err
	}

	return StatusReady, &view, nil
}

// SourceHash changes when the recipe's ingredients or main proteins change, which makes a stored swap stale. It is
// the hash the TypeScript generator stored: SHA-256 of the same JSON, byte for byte.
func SourceHash(recipe Recipe) string {
	proteins := slices.Clone(recipe.MainProteins)
	slices.Sort(proteins)
	if proteins == nil {
		proteins = []planning.Protein{}
	}
	ingredients := make([][]any, 0, len(recipe.Ingredients))
	for _, ingredient := range recipe.Ingredients {
		ingredients = append(ingredients, []any{ingredient.ID, ingredient.Position, ingredient.Item, ingredient.Amount, ingredient.Unit})
	}

	// A struct keeps JSON.stringify's key order; HTML characters stay as they are, as JavaScript writes them.
	source := struct {
		MainProteins []planning.Protein `json:"mainProteins"`
		Ingredients  [][]any            `json:"ingredients"`
	}{proteins, ingredients}
	var buffer jsonBuffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(source)
	sum := sha256.Sum256(buffer.trimmed())

	return hex.EncodeToString(sum[:])
}

func isFresh(stored *storedSwap, sourceHash string) bool {
	return stored != nil && stored.Status == "ready" &&
		stored.SourceHash != nil && *stored.SourceHash == sourceHash &&
		stored.PromptVersion != nil && *stored.PromptVersion == PromptVersion
}

func viewOf(recipe Recipe, diet planning.Diet, stored storedSwap) (View, error) {
	view := View{
		RecipeID: recipe.ID, Diet: diet, Locale: DefaultLocale, Note: stored.Note, Notes: stored.Translations,
		NutritionApproximate: true, Items: []ViewItem{},
	}
	if view.Notes == nil {
		view.Notes = []NoteText{}
	}
	if stored.CaloriesKcal != nil {
		view.Nutrition = &Nutrition{CaloriesKcal: *stored.CaloriesKcal, Carbohydrates: stored.Carbohydrates, Protein: stored.Protein, Fat: stored.Fat}
	}
	if stored.GeneratedAt != nil {
		generatedAt, err := time.Parse(time.RFC3339Nano, *stored.GeneratedAt)
		if err != nil {
			return View{}, fmt.Errorf("swap of %s has an unreadable generated_at %q", recipe.ID, *stored.GeneratedAt)
		}
		view.GeneratedAt = generatedAt.UTC().Format(javaScriptISOLayout)
	}

	for _, item := range stored.Items {
		index := slices.IndexFunc(recipe.Ingredients, func(ingredient Ingredient) bool { return ingredient.ID == item.RecipeIngredientID })
		if index < 0 {
			continue
		}
		original := recipe.Ingredients[index]
		texts := item.Texts
		if texts == nil {
			texts = []ItemText{}
		}
		view.Items = append(view.Items, ViewItem{
			Position: original.Position,
			Original: OriginalLine{Item: original.Item, Amount: original.Amount, Unit: original.Unit},
			Item:     item.Item, Texts: texts, Amount: item.Amount, Unit: item.Unit, ReplacementProtein: item.ReplacementProtein,
		})
	}
	slices.SortStableFunc(view.Items, func(a, b ViewItem) int { return a.Position - b.Position })

	return view, nil
}

func equals(column, value string) dataapi.Filter {
	encoded, _ := json.Marshal(value)

	return dataapi.Filter{Column: column, Operator: "eq", Value: encoded}
}

type jsonBuffer struct{ bytes []byte }

func (b *jsonBuffer) Write(data []byte) (int, error) {
	b.bytes = append(b.bytes, data...)

	return len(data), nil
}

// trimmed drops the newline Encoder.Encode ends with, which JSON.stringify does not write.
func (b *jsonBuffer) trimmed() []byte {
	if n := len(b.bytes); n > 0 && b.bytes[n-1] == '\n' {
		return b.bytes[:n-1]
	}

	return b.bytes
}
