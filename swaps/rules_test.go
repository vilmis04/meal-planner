package swaps

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"app/planning"
)

func pointer[T any](value T) *T { return &value }

func chickenRecipe(mainProteins ...planning.Protein) GenerationRecipe {
	return GenerationRecipe{
		Recipe: Recipe{
			ID:           "r1",
			Name:         "Vištiena su bulvėmis orkaitėje",
			MainProteins: mainProteins,
			Ingredients: []Ingredient{
				{ID: "i1", Position: 1, Item: "Vištienos filė", Amount: pointer(120.0), Unit: pointer("g")},
				{ID: "i2", Position: 2, Item: "Bulvės", Amount: pointer(200.0), Unit: pointer("g")},
				{ID: "i3", Position: 3, Item: "Druska"},
			},
		},
		CaloriesKcal: pointer(450.0), Carbohydrates: pointer(40.0), Protein: pointer(35.0), Fat: pointer(12.0),
	}
}

func baconAndChickenRecipe() GenerationRecipe {
	recipe := chickenRecipe("pork", "poultry")
	recipe.Ingredients = []Ingredient{
		{ID: "b1", Position: 1, Item: "Šoninė", Amount: pointer(30.0), Unit: pointer("g")},
		{ID: "b2", Position: 2, Item: "Vištienos krūtinėlė", Amount: pointer(80.0), Unit: pointer("g")},
	}

	return recipe
}

// soyChunks is the replacement of the chicken fillet with soy chunks; change copies it.
var soyChunks = map[string]any{
	"position": 1, "original_protein": "poultry", "item": "Sojų gabaliukai",
	"amount": 60, "unit": "g", "replacement_protein": "plant",
}

func change(swap map[string]any, changes map[string]any) map[string]any {
	changed := map[string]any{}
	for key, value := range swap {
		changed[key] = value
	}
	for key, value := range changes {
		changed[key] = value
	}

	return changed
}

func swapAnswer(swaps []map[string]any, extra map[string]any) json.RawMessage {
	answer := map[string]any{
		"swaps":     swaps,
		"note":      "Sojų gabaliukus išmirkyti 10 min.",
		"nutrition": map[string]any{"calories_kcal": 430, "carbohydrates": 42, "protein": 30, "fat": 11},
	}
	for key, value := range extra {
		answer[key] = value
	}
	encoded, _ := json.Marshal(answer)

	return encoded
}

func assertRejected(t *testing.T, errors []string, want string) {
	t.Helper()
	if !strings.Contains(strings.Join(errors, " | "), want) {
		t.Fatalf("errors = %q, want one containing %q", errors, want)
	}
}

func TestConflictingDiets(t *testing.T) {
	cases := []struct {
		proteins []planning.Protein
		want     []planning.Diet
	}{
		{[]planning.Protein{"beef"}, []planning.Diet{"vegetarian", "fish", "poultry", "pork"}},
		{[]planning.Protein{"pork"}, []planning.Diet{"vegetarian", "fish", "poultry"}},
		{[]planning.Protein{"poultry"}, []planning.Diet{"vegetarian", "fish"}},
		{[]planning.Protein{"fish"}, []planning.Diet{"vegetarian"}},
		{[]planning.Protein{"pork", "poultry"}, []planning.Diet{"vegetarian", "fish", "poultry"}},
		{[]planning.Protein{"egg_dairy"}, nil},
		{[]planning.Protein{"plant"}, nil},
		{[]planning.Protein{"other_meat"}, []planning.Diet{"vegetarian", "fish", "poultry", "pork", "beef"}},
	}
	for _, test := range cases {
		if got := ConflictingDiets(test.proteins); !slices.Equal(got, test.want) {
			t.Errorf("ConflictingDiets(%v) = %v, want %v", test.proteins, got, test.want)
		}
	}
	if got := excludedProteins("poultry", []planning.Protein{"pork", "poultry"}); !slices.Equal(got, []planning.Protein{"pork"}) {
		t.Errorf("excluded for poultry = %v", got)
	}
	swapped := swappedProteins([]planning.Protein{"pork", "poultry"}, []ValidatedItem{{OriginalProtein: "pork", ReplacementProtein: "egg_dairy"}})
	slices.Sort(swapped)
	if !slices.Equal(swapped, []planning.Protein{"egg_dairy", "poultry"}) {
		t.Errorf("swapped proteins = %v", swapped)
	}
}

func TestThePromptListsTheRecipeAndTheDietsRules(t *testing.T) {
	prompt := BuildPrompt(chickenRecipe("poultry"), "vegetarian", nil)
	for _, want := range []string{
		"Recipe: Vištiena su bulvėmis orkaitėje", "1. Vištienos filė: 120 g", "3. Druska: pagal skonį (to taste)",
		"does NOT allow: paukštiena (poultry)", "egg_dairy =", "plant =", "450 kcal",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "fish = ") || strings.Contains(prompt, "Your previous answer") {
		t.Errorf("prompt offers fish or a retry:\n%s", prompt)
	}

	retry := BuildPrompt(chickenRecipe("poultry"), "vegetarian", []string{"position 9: the recipe has no ingredient at this position"})
	if !strings.Contains(retry, "Your previous answer was rejected") || !strings.Contains(retry, "- position 9: the recipe has no ingredient at this position") {
		t.Errorf("retry prompt lacks the errors:\n%s", retry)
	}
}

func TestTheSchemaAsksForEveryFieldTheValidatorReads(t *testing.T) {
	item := swapResponseJSONSchema["properties"].(map[string]any)["swaps"].(map[string]any)["items"].(map[string]any)
	required := slices.Clone(item["required"].([]string))
	var properties []string
	for name := range item["properties"].(map[string]any) {
		properties = append(properties, name)
	}
	slices.Sort(required)
	slices.Sort(properties)
	if !slices.Equal(required, properties) {
		t.Fatalf("required %v, properties %v", required, properties)
	}
}

func TestValidateSwapAcceptsChickenToSoyChunks(t *testing.T) {
	swap, errors := ValidateSwap(chickenRecipe("poultry"), "vegetarian", swapAnswer([]map[string]any{soyChunks}, nil))
	if len(errors) > 0 {
		t.Fatal(errors)
	}
	item := swap.Items[0]
	if len(swap.Items) != 1 || item.RecipeIngredientID != "i1" || item.Position != 1 || item.OriginalProtein != "poultry" ||
		item.Item != "Sojų gabaliukai" || *item.Amount != 60 || *item.Unit != "g" || item.ReplacementProtein != "plant" {
		t.Fatalf("items = %+v", swap.Items)
	}
	if *swap.Note != "Sojų gabaliukus išmirkyti 10 min." || *swap.Nutrition != (ValidatedNutrition{430, 42, 30, 11}) {
		t.Fatalf("note %q, nutrition %+v", *swap.Note, swap.Nutrition)
	}

	fish := change(soyChunks, map[string]any{"item": "Menkės filė", "amount": 120, "replacement_protein": "fish"})
	if _, errors := ValidateSwap(chickenRecipe("poultry"), "fish", swapAnswer([]map[string]any{fish}, nil)); len(errors) > 0 {
		t.Fatalf("white fish for a fish diet: %v", errors)
	}
	imitation := change(soyChunks, map[string]any{"item": "Augalinė vištiena"})
	if _, errors := ValidateSwap(chickenRecipe("poultry"), "vegetarian", swapAnswer([]map[string]any{imitation}, nil)); len(errors) > 0 {
		t.Fatalf("plant-based imitation: %v", errors)
	}
}

func TestValidateSwapRejectsBadAnswers(t *testing.T) {
	chicken := chickenRecipe("poultry")
	cases := []struct {
		name   string
		recipe GenerationRecipe
		diet   planning.Diet
		answer json.RawMessage
		want   string
	}{
		{"no swaps", chicken, "vegetarian", json.RawMessage(`{"swaps": []}`), "swaps"},
		{"not an object", chicken, "vegetarian", json.RawMessage(`"not an object"`), "answer"},
		{"unknown position", chicken, "vegetarian", swapAnswer([]map[string]any{change(soyChunks, map[string]any{"position": 9})}, nil),
			"position 9: the recipe has no ingredient at this position"},
		{"replaced twice", chicken, "vegetarian", swapAnswer([]map[string]any{soyChunks, soyChunks}, nil), "position 1: replaced more than once"},
		{"protein the diet excludes", chicken, "vegetarian",
			swapAnswer([]map[string]any{change(soyChunks, map[string]any{"item": "Menkės filė", "replacement_protein": "fish"})}, nil),
			"position 1: replacement_protein fish is not allowed by the vegetarian diet"},
		{"meat named as plant", chicken, "vegetarian",
			swapAnswer([]map[string]any{change(soyChunks, map[string]any{"item": "Kalakutienos kumpis"})}, nil), "reads as poultry"},
		{"leaves an excluded protein", baconAndChickenRecipe(), "vegetarian", swapAnswer([]map[string]any{{
			"position": 1, "original_protein": "pork", "item": "Halloumi sūris", "amount": 30, "unit": "g", "replacement_protein": "egg_dairy",
		}}, nil), "every excluded protein needs a replacement; missing: poultry"},
		{"replaces an allowed protein", baconAndChickenRecipe(), "poultry", swapAnswer([]map[string]any{
			{"position": 1, "original_protein": "pork", "item": "Halloumi sūris", "amount": 30, "unit": "g", "replacement_protein": "egg_dairy"},
			{"position": 2, "original_protein": "poultry", "item": "Tofu", "amount": 80, "unit": "g", "replacement_protein": "plant"},
		}, nil), "original_protein must be one the diet excludes (pork)"},
		{"amount without unit", chicken, "vegetarian", swapAnswer([]map[string]any{change(soyChunks, map[string]any{"unit": nil})}, nil),
			"amount and unit must both be set"},
		{"zero amount", chicken, "vegetarian", swapAnswer([]map[string]any{change(soyChunks, map[string]any{"amount": 0})}, nil), "amount must be above 0"},
		{"far above the original", chicken, "vegetarian", swapAnswer([]map[string]any{change(soyChunks, map[string]any{"amount": 500})}, nil),
			"more than 3x the original amount"},
		{"empty item", chicken, "vegetarian", swapAnswer([]map[string]any{change(soyChunks, map[string]any{"item": "  "})}, nil), "item must be 1 to 120"},
		{"long item", chicken, "vegetarian", swapAnswer([]map[string]any{change(soyChunks, map[string]any{"item": strings.Repeat("x", 121)})}, nil),
			"item must be 1 to 120"},
		{"long note", chicken, "vegetarian", swapAnswer([]map[string]any{soyChunks}, map[string]any{"note": strings.Repeat("x", 301)}),
			"note must be at most 300"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, errors := ValidateSwap(test.recipe, test.diet, test.answer)
			assertRejected(t, errors, test.want)
		})
	}

	onlyBacon := swapAnswer([]map[string]any{{
		"position": 1, "original_protein": "pork", "item": "Halloumi sūris", "amount": 30, "unit": "g", "replacement_protein": "egg_dairy",
	}}, nil)
	if _, errors := ValidateSwap(baconAndChickenRecipe(), "poultry", onlyBacon); len(errors) > 0 {
		t.Fatalf("for a poultry diet only the bacon has to go: %v", errors)
	}
	toTaste := change(soyChunks, map[string]any{"amount": nil, "unit": nil})
	if _, errors := ValidateSwap(chicken, "vegetarian", swapAnswer([]map[string]any{toTaste}, nil)); len(errors) > 0 {
		t.Fatalf("a to-taste replacement: %v", errors)
	}
	otherUnit := change(soyChunks, map[string]any{"amount": 2, "unit": "vnt."})
	if _, errors := ValidateSwap(chicken, "vegetarian", swapAnswer([]map[string]any{otherUnit}, nil)); len(errors) > 0 {
		t.Fatalf("a different unit is not compared: %v", errors)
	}
}

func TestValidateSwapTrimsAndRoundsAndDropsImplausibleNutrition(t *testing.T) {
	chicken := chickenRecipe("poultry")
	trimmed, errors := ValidateSwap(chicken, "vegetarian",
		swapAnswer([]map[string]any{change(soyChunks, map[string]any{"item": " Tofu ", "unit": " g "})}, map[string]any{"note": " "}))
	if len(errors) > 0 || trimmed.Note != nil || trimmed.Items[0].Item != "Tofu" || *trimmed.Items[0].Unit != "g" {
		t.Fatalf("trimmed = %+v (%v)", trimmed, errors)
	}

	rounded, _ := ValidateSwap(chicken, "vegetarian", swapAnswer([]map[string]any{soyChunks},
		map[string]any{"nutrition": map[string]any{"calories_kcal": 431.456, "carbohydrates": 42, "protein": 30, "fat": 11}}))
	if rounded.Nutrition == nil || rounded.Nutrition.CaloriesKcal != 431.46 {
		t.Fatalf("rounded nutrition = %+v", rounded.Nutrition)
	}

	for name, nutrition := range map[string]any{
		"far below":  map[string]any{"calories_kcal": 200, "carbohydrates": 42, "protein": 30, "fat": 11},
		"far above":  map[string]any{"calories_kcal": 700, "carbohydrates": 42, "protein": 30, "fat": 11},
		"negative":   map[string]any{"calories_kcal": 430, "carbohydrates": -1, "protein": 30, "fat": 11},
		"incomplete": map[string]any{"calories_kcal": 430, "carbohydrates": nil, "protein": 30, "fat": 11},
		"missing":    nil,
	} {
		swap, errors := ValidateSwap(chicken, "vegetarian", swapAnswer([]map[string]any{soyChunks}, map[string]any{"nutrition": nutrition}))
		if len(errors) > 0 || swap.Nutrition != nil {
			t.Errorf("%s: nutrition = %+v (%v), want it dropped and the swap kept", name, swap.Nutrition, errors)
		}
	}

	unknown := chicken
	unknown.CaloriesKcal = nil
	sane, _ := ValidateSwap(unknown, "vegetarian", swapAnswer([]map[string]any{soyChunks}, nil))
	wild, _ := ValidateSwap(unknown, "vegetarian", swapAnswer([]map[string]any{soyChunks},
		map[string]any{"nutrition": map[string]any{"calories_kcal": 5000, "carbohydrates": 1, "protein": 1, "fat": 1}}))
	if sane.Nutrition == nil || sane.Nutrition.CaloriesKcal != 430 || wild.Nutrition != nil {
		t.Fatalf("without an original: sane %+v, wild %+v", sane.Nutrition, wild.Nutrition)
	}
}

func TestTheCacheDecision(t *testing.T) {
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	stored := func(status string, change func(*storedState)) *storedState {
		state := &storedState{Status: status, SourceHash: pointer("h1"), PromptVersion: pointer(PromptVersion)}
		if change != nil {
			change(state)
		}

		return state
	}
	later := now.Add(time.Minute)
	cases := []struct {
		name   string
		stored *storedState
		want   cacheAction
	}{
		{"nothing stored", nil, cacheGenerate},
		{"ready and current", stored("ready", nil), cacheHit},
		{"ingredients changed", stored("ready", func(s *storedState) { s.SourceHash = pointer("old") }), cacheGenerate},
		{"prompt changed", stored("ready", func(s *storedState) { s.PromptVersion = pointer(PromptVersion - 1) }), cacheGenerate},
		{"fresh claim", stored("pending", func(s *storedState) { s.ClaimedAt = pointer(now.Add(-claimTimeToLive + time.Second)) }), cacheWait},
		{"expired claim", stored("pending", func(s *storedState) { s.ClaimedAt = pointer(now.Add(-claimTimeToLive - time.Second)) }), cacheGenerate},
		{"failed, retry later", stored("failed", func(s *storedState) { s.RetryAfter = &later }), cacheUnavailable},
		{"failed, retry now", stored("failed", func(s *storedState) { s.RetryAfter = &now }), cacheGenerate},
		{"rejected", stored("rejected", nil), cacheGenerate},
	}
	for _, test := range cases {
		if got := decideFromCache(test.stored, "h1", now); got != test.want {
			t.Errorf("%s: %s, want %s", test.name, got, test.want)
		}
	}

	var minutes []float64
	for _, attempts := range []int{1, 2, 3, 7} {
		minutes = append(minutes, nextRetryAfter(attempts, now).Sub(now).Minutes())
	}
	if !slices.Equal(minutes, []float64{5, 60, 1440, 1440}) {
		t.Fatalf("retry delays = %v minutes", minutes)
	}
}
