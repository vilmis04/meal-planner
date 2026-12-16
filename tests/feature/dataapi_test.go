package feature_test

import (
	"context"
	"encoding/json"
	"testing"

	"app/dataapi"
	"app/tests"
)

// appSelects are the select strings of resources/js/utils, by table, as the pages send them.
var appSelects = map[string][]string{
	"household_members": {"household_id, user_id, role, joined_at, households(name), profiles(display_name, diet)"},
	"meal_plans": {
		"id, kind, start_date, day_count, include_snacks, snacks_on_list, created_at, schedule_id, meal_plan_participants(user_id)",
		"id, kind, start_date, day_count, include_snacks, snacks_on_list, created_at, schedule_id, meal_plan_participants(user_id), workdays, cooldown_days, meal_plan_slots(id, day_index, meal_type, recipe_id, fill_note, is_locked)",
		"id, start_date, include_snacks, meal_plan_slots(day_index, meal_type, recipe_id), meal_plan_participants(user_id)",
	},
	"notifications":             {"id, meal_plans!inner(id, kind, start_date, end_date)"},
	"shopping_lists":            {"id, source_version, generated_version, missing_swap_count, shopping_items(id, source, ingredient_id, name, category, amount, unit, is_extra, swapped_for, in_plan, state, is_removed, amount_override, added_by, purchases(shop_id, amount, unit))"},
	"recipe_protein_swap_items": {"item, recipe_protein_swap_item_translations(locale, item)"},
	"user_recipe_preferences":   {"recipe_id, rating"},
	"profiles":                  {"id, display_name, locale, theme, diet, show_nutrition"},
	"recipes": {
		"id, name, meal_type, portion_days, main_proteins, recipe_translations(locale, name)",
		"id, name, meal_type, instructions, portion_days, main_proteins, recipe_translations(locale, name, instructions), recipe_ingredients(position, item, amount, unit, recipe_ingredient_translations(locale, item, unit))",
		"id, calories_kcal, carbohydrates, protein, fat",
	},
	"plan_schedules":       {"kind, is_enabled, create_weekday, start_weekday, day_count, snacks_on_list, includes_all_members, plan_schedule_participants(user_id)"},
	"recipe_protein_swaps": {"recipe_id, diet, calories_kcal, carbohydrates, protein, fat"},
	"ingredients": {
		"id, name, ingredient_translations(locale, name)",
		"id, name, tip_tags, ingredient_translations(locale, name), ingredient_aliases(item)",
	},
	"tips":              {"id, tip, tags, tip_translations(locale, tip)"},
	"household_invites": {"expires_at"},
	"shops":             {"id, name"},
}

func TestEverySelectOfTheAppRuns(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	ada := tests.CreateUser(t, ctx, "ada@example.com")

	for table, selects := range appSelects {
		for _, columns := range selects {
			result := runAs(t, ctx, ada, dataapi.Query{Table: table, Select: columns, Limit: new(5)})
			if result.Error != nil {
				t.Errorf("%s(%s): %+v", table, columns, result.Error)
			}
		}
	}
}

func TestEmbeddingAnswersObjectsForParentsAndArraysForChildren(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	ada := tests.CreateUser(t, ctx, "ada@example.com")
	callAs(t, ctx, ada, "create_household", `{"household_name":"Home"}`)

	members := decode[[]struct {
		UserID     string `json:"user_id"`
		Role       string `json:"role"`
		Households struct {
			Name string `json:"name"`
		} `json:"households"`
		Profiles struct {
			Diet string `json:"diet"`
		} `json:"profiles"`
	}](t, runAs(t, ctx, ada, dataapi.Query{
		Table:  "household_members",
		Select: appSelects["household_members"][0],
		Order:  []dataapi.Order{{Column: "joined_at", Ascending: true}},
	}))

	if len(members) != 1 || members[0].UserID != ada || members[0].Households.Name != "Home" || members[0].Profiles.Diet == "" {
		t.Fatalf("members = %+v, want ada in Home with her diet", members)
	}

	recipes := decode[[]struct {
		ID           string            `json:"id"`
		Translations []json.RawMessage `json:"recipe_translations"`
	}](t, runAs(t, ctx, ada, dataapi.Query{Table: "recipes", Select: appSelects["recipes"][0], Limit: new(1)}))
	if len(recipes) != 1 || recipes[0].Translations == nil {
		t.Fatalf("recipes = %+v, want one recipe with an array of translations", recipes)
	}
}

func TestRowLevelSecurityDecidesWhatTheGatewayAnswers(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	ada := tests.CreateUser(t, ctx, "ada@example.com")
	grace := tests.CreateUser(t, ctx, "grace@example.com")
	callAs(t, ctx, ada, "create_household", `{"household_name":"Home"}`)

	members := decode[[]json.RawMessage](t, runAs(t, ctx, grace, dataapi.Query{Table: "household_members", Select: "user_id"}))
	if len(members) != 0 {
		t.Fatalf("grace sees %d of ada's household members, want none", len(members))
	}

	result := runAs(t, ctx, grace, dataapi.Query{
		Table: "profiles", Method: "update", Select: "id",
		Values:  json.RawMessage(`{"display_name":"Not Ada"}`),
		Filters: []dataapi.Filter{{Column: "id", Operator: "eq", Value: json.RawMessage(`"` + ada + `"`)}},
	})
	if updated := decode[[]json.RawMessage](t, result); len(updated) != 0 {
		t.Fatalf("grace updated %d of ada's profiles, want none", len(updated))
	}
}

func TestFiltersOnAnInnerEmbeddingLimitTheParents(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	ada := tests.CreateUser(t, ctx, "ada@example.com")

	result := runAs(t, ctx, ada, dataapi.Query{
		Table:  "notifications",
		Select: appSelects["notifications"][0],
		Filters: []dataapi.Filter{
			{Column: "kind", Operator: "eq", Value: json.RawMessage(`"plan_created"`)},
			{Column: "read_at", Operator: "is", Value: json.RawMessage(`null`)},
			{Column: "meal_plans.end_date", Operator: "gte", Value: json.RawMessage(`"2026-01-01"`)},
		},
		Order: []dataapi.Order{{Column: "created_at"}},
		Limit: new(10),
	})
	if result.Error != nil {
		t.Fatalf("notifications: %+v", result.Error)
	}

	result = runAs(t, ctx, ada, dataapi.Query{
		Table: "notifications", Select: "id",
		Filters: []dataapi.Filter{{Column: "meal_plans.end_date", Operator: "gte", Value: json.RawMessage(`"2026-01-01"`)}},
	})
	if result.Error == nil {
		t.Fatal("a filter on a table the select does not embed was accepted")
	}
}

func TestSingleAndMaybeSingleAnswerLikePostgREST(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	ada := tests.CreateUser(t, ctx, "ada@example.com")
	byID := func(id string) []dataapi.Filter {
		return []dataapi.Filter{{Column: "id", Operator: "eq", Value: json.RawMessage(`"` + id + `"`)}}
	}
	missing := "00000000-0000-0000-0000-000000000000"

	profile := runAs(t, ctx, ada, dataapi.Query{Table: "profiles", Select: "id", Filters: byID(ada), Single: "one"})
	if string(profile.Data) != `{"id":"`+ada+`"}` {
		t.Fatalf("single profile = %s", profile.Data)
	}

	none := runAs(t, ctx, ada, dataapi.Query{Table: "profiles", Select: "id", Filters: byID(missing), Single: "maybe"})
	if none.Error != nil || string(none.Data) != "null" {
		t.Fatalf("maybeSingle of nothing = %s, %+v; want null", none.Data, none.Error)
	}

	failed := runAs(t, ctx, ada, dataapi.Query{Table: "profiles", Select: "id", Filters: byID(missing), Single: "one"})
	if failed.Error == nil || failed.Error.Code != "PGRST116" {
		t.Fatalf("single of nothing = %+v, want PGRST116", failed.Error)
	}
}

func TestRatingsUpsertCountAndDelete(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	ada := tests.CreateUser(t, ctx, "ada@example.com")

	recipes := decode[[]struct {
		ID string `json:"id"`
	}](t, runAs(t, ctx, ada, dataapi.Query{Table: "recipes", Select: "id", Order: []dataapi.Order{{Column: "id", Ascending: true}}, Limit: new(2)}))
	if len(recipes) != 2 {
		t.Fatalf("want two seeded recipes, got %d", len(recipes))
	}

	for _, rating := range []string{"enjoy", "hate"} {
		upsert := runAs(t, ctx, ada, dataapi.Query{
			Table: "user_recipe_preferences", Method: "upsert", OnConflict: "user_id,recipe_id",
			Values: json.RawMessage(`{"user_id":"` + ada + `","recipe_id":"` + recipes[0].ID + `","rating":"` + rating + `"}`),
		})
		if upsert.Error != nil {
			t.Fatalf("upsert rating %s: %+v", rating, upsert.Error)
		}
	}

	counted := runAs(t, ctx, ada, dataapi.Query{
		Table: "user_recipe_preferences", Select: "recipe_id, rating", Count: "exact",
		Filters: []dataapi.Filter{{Column: "recipe_id", Operator: "in", Value: json.RawMessage(`["` + recipes[0].ID + `","` + recipes[1].ID + `"]`)}},
		Offset:  new(0), Limit: new(1),
	})
	ratings := decode[[]struct {
		Rating string `json:"rating"`
	}](t, counted)
	if counted.Count == nil || *counted.Count != 1 || len(ratings) != 1 || ratings[0].Rating != "hate" {
		t.Fatalf("ratings = %+v, count %v; want one hate", ratings, counted.Count)
	}

	deleted := runAs(t, ctx, ada, dataapi.Query{
		Table: "user_recipe_preferences", Method: "delete",
		Filters: []dataapi.Filter{
			{Column: "user_id", Operator: "eq", Value: json.RawMessage(`"` + ada + `"`)},
			{Column: "recipe_id", Operator: "eq", Value: json.RawMessage(`"` + recipes[0].ID + `"`)},
		},
	})
	if deleted.Error != nil {
		t.Fatalf("delete: %+v", deleted.Error)
	}
	left := runAs(t, ctx, ada, dataapi.Query{Table: "user_recipe_preferences", Select: "recipe_id", Count: "exact", Limit: new(0)})
	if left.Count == nil || *left.Count != 0 {
		t.Fatalf("ratings left = %v, want 0", left.Count)
	}
}

func TestNegatedFiltersOnArrays(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	ada := tests.CreateUser(t, ctx, "ada@example.com")

	result := runAs(t, ctx, ada, dataapi.Query{
		Table: "ingredients", Select: "id, tip_tags",
		Filters: []dataapi.Filter{{Column: "tip_tags", Operator: "eq", Value: json.RawMessage(`"{}"`), Negate: true}},
	})
	for _, ingredient := range decode[[]struct {
		TipTags []string `json:"tip_tags"`
	}](t, result) {
		if len(ingredient.TipTags) == 0 {
			t.Fatal("not.eq.{} answered an ingredient without tip tags")
		}
	}
}

func TestFunctionErrorsKeepTheirMessage(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	ada := tests.CreateUser(t, ctx, "ada@example.com")

	result := rpcAs(t, ctx, ada, "get_household_invite", `{"invite_token":"not-a-token"}`)
	if result.Error != nil {
		t.Fatalf("get_household_invite: %+v", result.Error)
	}

	unknown := rpcAs(t, ctx, ada, "get_household_invite", `{"token":"x"}`)
	if unknown.Error == nil {
		t.Fatal("an unknown argument was accepted")
	}
}

func runAs(t *testing.T, ctx context.Context, userID string, query dataapi.Query) dataapi.Result {
	t.Helper()

	return dataapi.AsUser(ctx, userID, func(ctx context.Context) dataapi.Result { return dataapi.Run(ctx, query) })
}

func rpcAs(t *testing.T, ctx context.Context, userID, name, arguments string) dataapi.Result {
	t.Helper()

	return dataapi.AsUser(ctx, userID, func(ctx context.Context) dataapi.Result {
		return dataapi.Call(ctx, name, json.RawMessage(arguments))
	})
}

func callAs(t *testing.T, ctx context.Context, userID, name, arguments string) {
	t.Helper()

	if result := rpcAs(t, ctx, userID, name, arguments); result.Error != nil {
		t.Fatalf("%s: %+v", name, result.Error)
	}
}

func decode[T any](t *testing.T, result dataapi.Result) T {
	t.Helper()

	rows, err := dataapi.Rows[T](result)
	if err != nil {
		t.Fatal(err)
	}

	return rows
}
