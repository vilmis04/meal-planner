package swaps

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"go.laravel.com/db"

	"app/dataapi"
	"app/planning"
	"app/rls"
)

// lastErrorLength is how much of a failure's message is kept on the swap's row.
const lastErrorLength = 1000

const generationSwapColumns = "status, claimed_at, retry_after, attempts, " + swapColumns

// Key names a stored swap: a recipe and a diet, in DefaultLocale.
type Key struct {
	RecipeID string
	Diet     planning.Diet
}

func (k Key) String() string { return fmt.Sprintf("%s/%s/%s", k.RecipeID, k.Diet, DefaultLocale) }

// Store is where swaps are read and written. The service depends on it only, so its logic is tested with an
// in-memory one.
type Store interface {
	LoadRecipe(ctx context.Context, recipeID string) (*GenerationRecipe, error)
	// LoadRecipeLineTranslations are the recipe's own lines in locale, by recipe ingredient ID.
	LoadRecipeLineTranslations(ctx context.Context, recipeID, locale string) (map[string]string, error)
	LoadSwap(ctx context.Context, key Key) (*StoredSwap, error)
	// Claim reserves the pair for this run, for exactly one caller; false means another run has it or the stored
	// swap is still good.
	Claim(ctx context.Context, key Key, sourceHash string) (bool, error)
	Save(ctx context.Context, key Key, swap ValidatedSwap, sourceHash, model string) error
	SaveTranslation(ctx context.Context, key Key, translation Translation) error
	MarkFailed(ctx context.Context, key Key, attempts int, message string, retryAfter time.Time) error
}

// StoredSwap is a swap's row with its items and translations.
type StoredSwap struct {
	storedSwap
	ClaimedAt  *time.Time `json:"claimed_at"`
	RetryAfter *time.Time `json:"retry_after"`
	Attempts   int        `json:"attempts"`
}

func (s *StoredSwap) state() *storedState {
	if s == nil {
		return nil
	}

	return &storedState{
		Status: s.Status, SourceHash: s.SourceHash, PromptVersion: s.PromptVersion,
		ClaimedAt: s.ClaimedAt, RetryAfter: s.RetryAfter,
	}
}

// DatabaseStore is the Store of the app's database. It works as the service role, which sees pending and failed
// swaps that row level security hides from people.
type DatabaseStore struct{}

func (DatabaseStore) LoadRecipe(ctx context.Context, recipeID string) (*GenerationRecipe, error) {
	recipe, err := dataapi.Read[*GenerationRecipe](ctx, "", dataapi.Query{
		Table: "recipes", Select: recipeColumns, Single: "maybe",
		Filters: []dataapi.Filter{equals("id", recipeID)},
	})
	if err != nil {
		return nil, fmt.Errorf("loading recipe %s: %w", recipeID, err)
	}
	if recipe != nil {
		slices.SortStableFunc(recipe.Ingredients, func(a, b Ingredient) int { return a.Position - b.Position })
	}

	return recipe, nil
}

func (DatabaseStore) LoadRecipeLineTranslations(ctx context.Context, recipeID, locale string) (map[string]string, error) {
	type line struct {
		RecipeIngredientID string `db:"recipe_ingredient_id"`
		Item               string `db:"item"`
	}
	lines, err := rls.ServiceValue(ctx, func(ctx context.Context) ([]line, error) {
		return db.Select[line](ctx, `
			select translation.recipe_ingredient_id::text as recipe_ingredient_id, translation.item
			from public.recipe_ingredient_translations translation
			join public.recipe_ingredients ingredient on ingredient.id = translation.recipe_ingredient_id
			where ingredient.recipe_id = ?::uuid and translation.locale = ?`, recipeID, locale)
	})
	if err != nil {
		return nil, fmt.Errorf("loading the %s lines of recipe %s: %w", locale, recipeID, err)
	}

	byIngredient := make(map[string]string, len(lines))
	for _, translated := range lines {
		byIngredient[translated.RecipeIngredientID] = translated.Item
	}

	return byIngredient, nil
}

func (DatabaseStore) LoadSwap(ctx context.Context, key Key) (*StoredSwap, error) {
	stored, err := dataapi.Read[*StoredSwap](ctx, "", dataapi.Query{
		Table: "recipe_protein_swaps", Select: generationSwapColumns, Single: "maybe",
		Filters: []dataapi.Filter{equals("recipe_id", key.RecipeID), equals("diet", string(key.Diet)), equals("locale", DefaultLocale)},
	})
	if err != nil {
		return nil, fmt.Errorf("loading the swap %s: %w", key, err)
	}

	return stored, nil
}

func (DatabaseStore) Claim(ctx context.Context, key Key, sourceHash string) (bool, error) {
	claimed, err := rls.ServiceValue(ctx, func(ctx context.Context) (bool, error) {
		return db.SelectOne[bool](ctx, "select public.claim_recipe_protein_swap(?::uuid, ?, ?, ?, ?::smallint)",
			key.RecipeID, string(key.Diet), DefaultLocale, sourceHash, PromptVersion)
	})
	if err != nil {
		return false, fmt.Errorf("claiming the swap %s: %w", key, err)
	}

	return claimed, nil
}

func (DatabaseStore) Save(ctx context.Context, key Key, swap ValidatedSwap, sourceHash, model string) error {
	items := make([]map[string]any, 0, len(swap.Items))
	for _, item := range swap.Items {
		items = append(items, map[string]any{
			"recipe_ingredient_id": item.RecipeIngredientID,
			"original_protein":     item.OriginalProtein,
			"item":                 item.Item,
			"amount":               item.Amount,
			"unit":                 item.Unit,
			"replacement_protein":  item.ReplacementProtein,
		})
	}
	fields := map[string]any{
		"recipe_id": key.RecipeID, "diet": key.Diet, "locale": DefaultLocale, "note": swap.Note,
		"calories_kcal": nil, "carbohydrates": nil, "protein": nil, "fat": nil,
		"source_hash": sourceHash, "model": model, "prompt_version": PromptVersion, "items": items,
	}
	if swap.Nutrition != nil {
		fields["calories_kcal"] = swap.Nutrition.CaloriesKcal
		fields["carbohydrates"] = swap.Nutrition.Carbohydrates
		fields["protein"] = swap.Nutrition.Protein
		fields["fat"] = swap.Nutrition.Fat
	}

	if err := callWithJSON(ctx, "select public.save_recipe_protein_swap(?::jsonb)", fields); err != nil {
		return fmt.Errorf("saving the swap %s: %w", key, err)
	}

	return nil
}

func (DatabaseStore) SaveTranslation(ctx context.Context, key Key, translation Translation) error {
	items := make([]map[string]any, 0, len(translation.Items))
	for _, item := range translation.Items {
		items = append(items, map[string]any{
			"recipe_ingredient_id": item.RecipeIngredientID,
			"source_item":          item.SourceItem,
			"item":                 item.Item,
		})
	}
	fields := map[string]any{
		"recipe_id": key.RecipeID, "diet": key.Diet, "locale": DefaultLocale,
		"translation_locale": translation.Locale, "source_note": translation.SourceNote, "note": translation.Note,
		"items": items,
	}

	if err := callWithJSON(ctx, "select public.save_recipe_protein_swap_translation(?::jsonb)", fields); err != nil {
		return fmt.Errorf("saving the %s swap %s: %w", translation.Locale, key, err)
	}

	return nil
}

func (DatabaseStore) MarkFailed(ctx context.Context, key Key, attempts int, message string, retryAfter time.Time) error {
	if runes := []rune(message); len(runes) > lastErrorLength {
		message = string(runes[:lastErrorLength])
	}
	err := rls.AsService(ctx, func(ctx context.Context) error {
		_, err := db.Exec(ctx, `
			update public.recipe_protein_swaps
			set status = 'failed', claimed_at = null, attempts = ?, last_error = ?, retry_after = ?
			where recipe_id = ?::uuid and diet = ? and locale = ? and status = 'pending'`,
			attempts, message, retryAfter, key.RecipeID, string(key.Diet), DefaultLocale)

		return err
	})
	if err != nil {
		return fmt.Errorf("marking the swap %s failed: %w", key, err)
	}

	return nil
}

func callWithJSON(ctx context.Context, query string, fields map[string]any) error {
	encoded, err := json.Marshal(fields)
	if err != nil {
		return err
	}

	return rls.AsService(ctx, func(ctx context.Context) error {
		_, err := db.Exec(ctx, query, string(encoded))

		return err
	})
}
