package feature_test

import (
	"net/http"
	"slices"
	"testing"

	"go.laravel.com/laraveltest"

	"app/tests"
)

type gatewayAnswer[T any] struct {
	Data  T `json:"data"`
	Error *struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	} `json:"error"`
}

type planSlots struct {
	ID    string     `json:"id"`
	Slots []planSlot `json:"meal_plan_slots"`
}

type planSlot struct {
	ID       string  `json:"id"`
	RecipeID *string `json:"recipe_id"`
	MealType string  `json:"meal_type"`
	IsLocked bool    `json:"is_locked"`
}

func TestGenerateSwapAndShoppingListOfAPlan(t *testing.T) {
	client := tests.New(t)
	client.PostJSON("/register", map[string]string{"email": "ada@example.com", "password": "correct horse"}).AssertOK()
	planID := createPlan(t, client)

	generated := client.PostJSON("/api/plans/"+planID+"/generate", map[string]any{"mode": "fill_empty", "seed": 42}).AssertOK().
		JSON[struct {
		Status      string `json:"status"`
		FilledCount int    `json:"filledCount"`
		Seed        uint32 `json:"seed"`
	}]()
	if generated.Status != "generated" || generated.FilledCount == 0 || generated.Seed != 42 {
		t.Fatalf("generate = %+v", generated)
	}

	again := client.PostJSON("/api/plans/"+planID+"/generate", nil).AssertConflict().JSON[map[string]string]()
	if again["status"] != "nothing-to-fill" {
		t.Fatalf("second fill = %v, want nothing-to-fill", again)
	}

	plan := readPlan(t, client, planID)
	slot := plan.Slots[slices.IndexFunc(plan.Slots, func(slot planSlot) bool { return slot.MealType == "dinner" })]
	swapped := client.PostJSON("/api/plans/"+planID+"/slots/"+slot.ID+"/swap", map[string]any{"seed": 7}).AssertOK().JSON[map[string]any]()
	if swapped["status"] != "swapped" {
		t.Fatalf("swap = %v", swapped)
	}

	list := client.PostJSON("/api/plans/"+planID+"/shopping-list", nil).AssertOK().JSON[struct {
		Status    string `json:"status"`
		ItemCount int    `json:"itemCount"`
	}]()
	if list.Status != "refreshed" || list.ItemCount == 0 {
		t.Fatalf("shopping list = %+v, want a refreshed list with items", list)
	}
	upToDate := client.PostJSON("/api/plans/"+planID+"/shopping-list", nil).AssertOK().JSON[map[string]any]()
	if upToDate["status"] != "up-to-date" || len(upToDate) != 1 {
		t.Fatalf("second refresh = %v, want only up-to-date", upToDate)
	}
}

func TestAdjustedGenerationKeepsTheExcludedProteinsOut(t *testing.T) {
	client := tests.New(t)
	client.PostJSON("/register", map[string]string{"email": "ada@example.com", "password": "correct horse"}).AssertOK()
	planID := createPlan(t, client)

	constraints := map[string]any{
		"excludedProteins":    []map[string]any{{"protein": "poultry", "dayIndexes": nil, "mealTypes": nil}},
		"excludedIngredients": []any{},
		"quickMeals":          []map[string]any{{"dayIndexes": []int{1}, "mealTypes": []string{"dinner"}}},
	}
	client.PostJSON("/api/plans/"+planID+"/generate", map[string]any{"mode": "regenerate_unlocked", "seed": 3, "constraints": constraints}).AssertOK()

	recipes := client.PostJSON("/data/query", map[string]any{
		"table": "meal_plan_slots", "select": "recipe_id, recipes(main_proteins)",
		"filters": []map[string]any{{"column": "plan_id", "operator": "eq", "value": planID}},
	}).AssertOK().JSON[gatewayAnswer[[]struct {
		Recipe *struct {
			MainProteins []string `json:"main_proteins"`
		} `json:"recipes"`
	}]]()
	for _, slot := range recipes.Data {
		if slot.Recipe != nil {
			for _, protein := range slot.Recipe.MainProteins {
				if protein == "poultry" {
					t.Fatal("an adjustment without poultry planned poultry")
				}
			}
		}
	}

	client.PostJSON("/api/plans/"+planID+"/generate", map[string]any{"constraints": map[string]any{
		"excludedProteins": []map[string]any{{"protein": "dragon", "dayIndexes": nil, "mealTypes": nil}}, "excludedIngredients": []any{}, "quickMeals": []any{},
	}}).AssertBadRequest()
	client.PostJSON("/api/plans/"+planID+"/generate", map[string]any{"seed": -1}).AssertBadRequest()
}

func TestPlanEndpointsAnswerNotFoundForOtherPeoplesPlans(t *testing.T) {
	client := tests.New(t)
	client.PostJSON("/register", map[string]string{"email": "ada@example.com", "password": "correct horse"}).AssertOK()
	planID := createPlan(t, client)

	grace := client.NewBrowser()
	grace.PostJSON("/register", map[string]string{"email": "grace@example.com", "password": "correct horse"}).AssertOK()
	grace.PostJSON("/api/plans/"+planID+"/generate", nil).AssertNotFound()
	grace.PostJSON("/api/plans/"+planID+"/shopping-list", nil).AssertNotFound()
	grace.PostJSON("/api/plans/"+planID+"/adjustment", map[string]string{"text": "no fish"}).AssertServiceUnavailable()
	grace.Get("/api/plan-adjustment/availability").AssertOK()
}

func TestProteinSwapsAreReadNeverGenerated(t *testing.T) {
	client := tests.New(t)
	client.PostJSON("/register", map[string]string{"email": "ada@example.com", "password": "correct horse"}).AssertOK()

	recipes := client.PostJSON("/data/query", map[string]any{
		"table": "recipes", "select": "id, main_proteins", "order": []map[string]any{{"column": "id", "ascending": true}},
	}).AssertOK().JSON[gatewayAnswer[[]struct {
		ID           string   `json:"id"`
		MainProteins []string `json:"main_proteins"`
	}]]()
	var meatRecipe, plainRecipe string
	for _, recipe := range recipes.Data {
		switch {
		case len(recipe.MainProteins) == 1 && recipe.MainProteins[0] == "beef" && meatRecipe == "":
			meatRecipe = recipe.ID
		case len(recipe.MainProteins) == 1 && recipe.MainProteins[0] == "plant" && plainRecipe == "":
			plainRecipe = recipe.ID
		}
	}
	if meatRecipe == "" || plainRecipe == "" {
		t.Fatal("the seeded recipes need a beef and a plant one")
	}

	missing := client.Get("/api/recipes/" + meatRecipe + "/swaps/vegetarian").AssertNotFound().JSON[map[string]string]()
	notNeeded := client.Get("/api/recipes/" + plainRecipe + "/swaps/vegetarian").AssertNotFound().JSON[map[string]string]()
	if missing["status"] != "missing" || notNeeded["status"] != "not-needed" {
		t.Fatalf("swaps = %v and %v, want missing and not-needed", missing, notNeeded)
	}
	client.Get("/api/recipes/" + meatRecipe + "/swaps/carnivore").AssertStatus(http.StatusBadRequest)
}

func createPlan(t *testing.T, client *laraveltest.Client) string {
	t.Helper()

	created := client.PostJSON("/data/rpc/create_meal_plan", map[string]any{
		"plan_kind": "individual", "plan_start_date": "2026-12-14", "plan_day_count": 4,
		"plan_include_snacks": false, "plan_snacks_on_list": false, "plan_workdays": []int{1, 2, 3, 4, 5}, "plan_cooldown_days": 7,
	}).AssertOK().JSON[gatewayAnswer[string]]()
	if created.Error != nil || created.Data == "" {
		t.Fatalf("create_meal_plan: %+v", created.Error)
	}

	return created.Data
}

func readPlan(t *testing.T, client *laraveltest.Client, planID string) planSlots {
	t.Helper()

	plan := client.PostJSON("/data/query", map[string]any{
		"table": "meal_plans", "select": "id, meal_plan_slots(id, recipe_id, meal_type, is_locked)", "single": "one",
		"filters": []map[string]any{{"column": "id", "operator": "eq", "value": planID}},
	}).AssertOK().JSON[gatewayAnswer[planSlots]]()
	if plan.Error != nil || len(plan.Data.Slots) == 0 {
		t.Fatalf("plan %s: %+v", planID, plan.Error)
	}

	return plan.Data
}
