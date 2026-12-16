package feature_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"go.laravel.com/db"

	"app/ai"
	"app/planning"
	"app/swaps"
	"app/tests"
)

// scriptedAI answers each prompt with the next answer.
type scriptedAI struct{ answers []string }

func (s *scriptedAI) Model() string { return "scripted" }

func (s *scriptedAI) GenerateJSON(context.Context, string, any) (json.RawMessage, error) {
	if len(s.answers) == 0 {
		return nil, &ai.Error{Message: "no answer left"}
	}
	answer := s.answers[0]
	s.answers = s.answers[1:]

	return json.RawMessage(answer), nil
}

func TestSwapsAreGeneratedStoredTranslatedAndReadBack(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	// A seeded recipe with poultry: its first poultry line is the one to replace for a vegetarian.
	type poultryLine struct {
		RecipeID string `db:"recipe_id"`
		Position int    `db:"position"`
	}
	line, err := db.SelectOne[poultryLine](ctx, `
		select recipe.id::text as recipe_id, min(ingredient.position) as position
		from public.recipes recipe
		join public.recipe_ingredients ingredient on ingredient.recipe_id = recipe.id
		where recipe.main_proteins = array['poultry']::text[] and ingredient.item ilike '%vištien%'
		group by recipe.id
		order by recipe.id
		limit 1`)
	if err != nil {
		t.Fatal(err)
	}

	swapAnswer, _ := json.Marshal(map[string]any{
		"swaps": []map[string]any{{
			"position": line.Position, "original_protein": "poultry", "item": "Tofu",
			"amount": nil, "unit": nil, "replacement_protein": "plant",
		}},
		"note":      "Tofu nusausinkite.",
		"nutrition": nil,
	})
	translationAnswer, _ := json.Marshal(map[string]any{
		"items": []map[string]any{{"position": line.Position, "item": "Tofu"}},
		"note":  "Pat the tofu dry.",
	})
	service := &swaps.Service{Store: swaps.DatabaseStore{}, AI: &scriptedAI{answers: []string{string(swapAnswer), string(translationAnswer)}}}
	diet := planning.Diet("vegetarian")

	generated, err := service.Generate(ctx, line.RecipeID, diet)
	if err != nil || generated.Status != swaps.GenerateReady || !generated.Generated {
		t.Fatalf("generate = %+v (%v)", generated, err)
	}
	translated, err := service.Translate(ctx, line.RecipeID, diet, "en")
	if err != nil || translated.Status != swaps.TranslateTranslated {
		t.Fatalf("translate = %+v (%v)", translated, err)
	}

	status, view, err := swaps.Read(ctx, line.RecipeID, diet)
	if err != nil || status != swaps.StatusReady {
		t.Fatalf("read = %s (%v)", status, err)
	}
	if len(view.Items) != 1 || view.Items[0].Item != "Tofu" || len(view.Items[0].Texts) != 2 || len(view.Notes) != 2 {
		t.Fatalf("view = %+v", view)
	}

	// Stored now: neither asks the AI again (it has no answer left).
	if again, err := service.Generate(ctx, line.RecipeID, diet); err != nil || again.Status != swaps.GenerateReady || again.Generated {
		t.Fatalf("second generate = %+v (%v)", again, err)
	}
	if again, err := service.Translate(ctx, line.RecipeID, diet, "en"); err != nil || again.Status != swaps.TranslatePresent {
		t.Fatalf("second translate = %+v (%v)", again, err)
	}
}

func TestAFailedSwapIsStoredWithItsRetryTime(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	recipeID, err := db.SelectOne[string](ctx,
		"select id::text from public.recipes where main_proteins = array['beef']::text[] order by id limit 1")
	if err != nil {
		t.Fatal(err)
	}

	service := &swaps.Service{Store: swaps.DatabaseStore{}, AI: &scriptedAI{}}
	result, err := service.Generate(ctx, recipeID, "vegetarian")
	if err != nil || result.Status != swaps.GenerateUnavailable {
		t.Fatalf("generate = %+v (%v)", result, err)
	}

	type failedSwap struct {
		Status   string `db:"status"`
		Attempts int    `db:"attempts"`
	}
	stored, err := db.SelectOne[failedSwap](ctx,
		"select status, attempts from public.recipe_protein_swaps where recipe_id = ?::uuid and diet = 'vegetarian'", recipeID)
	if err != nil || stored.Status != "failed" || stored.Attempts != 1 {
		t.Fatalf("stored = %+v (%v)", stored, err)
	}
	// PostgreSQL keeps microseconds.
	wantRetryAfter := result.RetryAfter.Truncate(time.Microsecond)
	if again, _ := service.Generate(ctx, recipeID, "vegetarian"); again.Status != swaps.GenerateUnavailable || !again.RetryAfter.Equal(wantRetryAfter) {
		t.Fatalf("before the retry time = %+v, want unavailable until %s", again, result.RetryAfter)
	}
}
