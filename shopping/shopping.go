// Package shopping keeps a plan's shopping list in step with the plan. The list is rebuilt only while it is out of
// date (shopping_lists.generated_version behind source_version, which the database moves whenever the slots,
// participants, snack options, a participant's diet or a protein swap change). A plan changed while its list was being
// built refuses the write (list_changed), and the list is built again from what is there now.
//
// A person's refresh reads and writes as them: row level security decides which plan they may open and whose diets
// they may read, and apply_shopping_list_generation() checks access again before it writes. The scheduled plans
// command does the same as the service role and writes with write_shopping_list_generation().
package shopping

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"app/dataapi"
	"app/planning"
)

type Status string

const (
	StatusUpToDate    Status = "up-to-date"
	StatusRefreshed   Status = "refreshed"
	StatusListChanged Status = "list-changed"
	StatusNotFound    Status = "not-found"
)

const (
	// maxAttempts: a plan that changes this many times while its list is built is being edited right now; the next
	// open catches up.
	maxAttempts = 3
	// defaultSwapLocale is the language the swap's items are written in, the one the ingredient aliases match.
	defaultSwapLocale  = "lt"
	listChangedMessage = "list_changed"

	planColumns   = "id, include_snacks, snacks_on_list, meal_plan_slots(meal_type, recipe_id), meal_plan_participants(user_id), shopping_lists(source_version, generated_version)"
	recipeColumns = "id, portion_days, main_proteins, recipe_ingredients(id, item, amount, unit)"
	swapColumns   = "recipe_id, diet, recipe_protein_swap_items(recipe_ingredient_id, item, amount, unit)"
	aliasColumns  = "item, ingredients(id, name, category, on_shopping_list)"
)

type Result struct {
	Status           Status `json:"status"`
	ItemCount        *int   `json:"itemCount,omitempty"`
	MissingSwapCount *int   `json:"missingSwapCount,omitempty"`
}

// Store reads and writes as one person, or as the service role for scheduled plans.
type Store struct {
	userID        string
	writeFunction string
	aliases       map[string]planning.ShoppingIngredient
}

func ForUser(userID string) *Store {
	return &Store{userID: userID, writeFunction: "apply_shopping_list_generation"}
}

// ForService serves a whole run of the scheduled plans command, so the ingredient aliases are read once.
func ForService() *Store {
	return &Store{writeFunction: "write_shopping_list_generation"}
}

// Refresh brings the plan's shopping list up to date.
func (s *Store) Refresh(ctx context.Context, planID string) (Result, error) {
	for range maxAttempts {
		plan, err := s.loadPlan(ctx, planID)
		if err != nil || plan == nil {
			return Result{Status: StatusNotFound}, err
		}
		if plan.ShoppingList.GeneratedVersion >= plan.ShoppingList.SourceVersion {
			return Result{Status: StatusUpToDate}, nil
		}

		build, err := s.build(ctx, plan)
		if err != nil {
			return Result{}, err
		}
		applied, err := s.apply(ctx, planID, plan.ShoppingList.SourceVersion, build)
		if err != nil {
			return Result{}, err
		}
		if applied {
			itemCount, missingSwapCount := len(build.Items), build.MissingSwapCount
			return Result{Status: StatusRefreshed, ItemCount: &itemCount, MissingSwapCount: &missingSwapCount}, nil
		}
	}

	return Result{Status: StatusListChanged}, nil
}

type storedPlan struct {
	ID            string `json:"id"`
	IncludeSnacks bool   `json:"include_snacks"`
	SnacksOnList  bool   `json:"snacks_on_list"`
	Slots         []struct {
		MealType planning.MealType `json:"meal_type"`
		RecipeID *string           `json:"recipe_id"`
	} `json:"meal_plan_slots"`
	Participants []struct {
		UserID string `json:"user_id"`
	} `json:"meal_plan_participants"`
	// One list per plan (shopping_lists_plan_id_key), so it is embedded as an object.
	ShoppingList *struct {
		SourceVersion    int64 `json:"source_version"`
		GeneratedVersion int64 `json:"generated_version"`
	} `json:"shopping_lists"`
}

func (s *Store) loadPlan(ctx context.Context, planID string) (*storedPlan, error) {
	plan, err := dataapi.Read[*storedPlan](ctx, s.userID, dataapi.Query{
		Table: "meal_plans", Select: planColumns, Single: "maybe",
		Filters: []dataapi.Filter{{Column: "id", Operator: "eq", Value: jsonValue(planID)}},
	})
	if err != nil {
		return nil, fmt.Errorf("loading plan %s for its shopping list: %w", planID, err)
	}
	if plan != nil && plan.ShoppingList == nil {
		return nil, fmt.Errorf("plan %s has no shopping list", planID)
	}

	return plan, nil
}

func (s *Store) build(ctx context.Context, plan *storedPlan) (planning.ShoppingListBuild, error) {
	var recipeIDs []string
	for _, slot := range plan.Slots {
		if slot.RecipeID != nil && !slices.Contains(recipeIDs, *slot.RecipeID) {
			recipeIDs = append(recipeIDs, *slot.RecipeID)
		}
	}
	if len(recipeIDs) == 0 || len(plan.Participants) == 0 {
		return planning.ShoppingListBuild{Items: []planning.GeneratedShoppingItem{}}, nil
	}

	participantIDs := make([]string, 0, len(plan.Participants))
	for _, participant := range plan.Participants {
		participantIDs = append(participantIDs, participant.UserID)
	}
	diets, err := s.loadDiets(ctx, participantIDs)
	if err != nil {
		return planning.ShoppingListBuild{}, err
	}
	recipes, err := s.loadRecipes(ctx, recipeIDs)
	if err != nil {
		return planning.ShoppingListBuild{}, err
	}
	aliases, err := s.loadAliases(ctx)
	if err != nil {
		return planning.ShoppingListBuild{}, err
	}

	participants := make([]planning.ShoppingParticipant, 0, len(participantIDs))
	var swapDiets []string
	for _, userID := range participantIDs {
		diet, ok := diets[userID]
		// Guessing "full" would put meat on a vegetarian's list, so an unreadable diet fails the build instead.
		if !ok {
			return planning.ShoppingListBuild{}, fmt.Errorf("the diet of participant %s of plan %s could not be read", userID, plan.ID)
		}
		participants = append(participants, planning.ShoppingParticipant{UserID: userID, Diet: diet})
		needsSwap := false
		for _, recipe := range recipes {
			if !planning.IsRecipeCompatible(diet, recipe.MainProteins) {
				needsSwap = true
			}
		}
		if needsSwap && !slices.Contains(swapDiets, string(diet)) {
			swapDiets = append(swapDiets, string(diet))
		}
	}

	swaps := planning.ShoppingSwaps{}
	if len(swapDiets) > 0 {
		if swaps, err = s.loadSwaps(ctx, recipeIDs, swapDiets); err != nil {
			return planning.ShoppingListBuild{}, err
		}
	}

	slots := make([]planning.ShoppingSlot, 0, len(plan.Slots))
	for _, slot := range plan.Slots {
		slots = append(slots, planning.ShoppingSlot{MealType: slot.MealType, RecipeID: slot.RecipeID})
	}

	return planning.BuildShoppingList(planning.ShoppingListInput{
		Slots:         slots,
		IncludeSnacks: plan.IncludeSnacks,
		SnacksOnList:  plan.SnacksOnList,
		Participants:  participants,
		Recipes:       recipes,
		Swaps:         swaps,
		Aliases:       aliases,
	}), nil
}

func (s *Store) loadDiets(ctx context.Context, userIDs []string) (map[string]planning.Diet, error) {
	rows, err := dataapi.Read[[]struct {
		ID   string        `json:"id"`
		Diet planning.Diet `json:"diet"`
	}](ctx, s.userID, dataapi.Query{
		Table: "profiles", Select: "id, diet",
		Filters: []dataapi.Filter{{Column: "id", Operator: "in", Value: jsonValue(userIDs)}},
	})
	if err != nil {
		return nil, fmt.Errorf("loading the participants' diets: %w", err)
	}

	diets := make(map[string]planning.Diet, len(rows))
	for _, row := range rows {
		diets[row.ID] = row.Diet
	}

	return diets, nil
}

func (s *Store) loadRecipes(ctx context.Context, recipeIDs []string) (map[string]planning.ShoppingRecipe, error) {
	rows, err := dataapi.Read[[]planning.ShoppingRecipe](ctx, s.userID, dataapi.Query{
		Table: "recipes", Select: recipeColumns,
		Filters: []dataapi.Filter{{Column: "id", Operator: "in", Value: jsonValue(recipeIDs)}},
	})
	if err != nil {
		return nil, fmt.Errorf("loading the plan's recipes: %w", err)
	}

	recipes := make(map[string]planning.ShoppingRecipe, len(rows))
	for _, recipe := range rows {
		if recipe.PortionDays < 1 {
			return nil, fmt.Errorf("recipe %s has %d portion days", recipe.ID, recipe.PortionDays)
		}
		for _, ingredient := range recipe.Ingredients {
			if ingredient.Amount != nil && *ingredient.Amount <= 0 {
				return nil, fmt.Errorf("recipe %s has a non-positive amount of %s", recipe.ID, ingredient.Item)
			}
		}
		recipes[recipe.ID] = recipe
	}

	return recipes, nil
}

func (s *Store) loadSwaps(ctx context.Context, recipeIDs, diets []string) (planning.ShoppingSwaps, error) {
	// Row level security shows ready swaps only; the filter says so too.
	rows, err := dataapi.Read[[]struct {
		RecipeID string        `json:"recipe_id"`
		Diet     planning.Diet `json:"diet"`
		Items    []struct {
			RecipeIngredientID string `json:"recipe_ingredient_id"`
			planning.ShoppingSwapItem
		} `json:"recipe_protein_swap_items"`
	}](ctx, s.userID, dataapi.Query{
		Table: "recipe_protein_swaps", Select: swapColumns,
		Filters: []dataapi.Filter{
			{Column: "status", Operator: "eq", Value: jsonValue("ready")},
			{Column: "locale", Operator: "eq", Value: jsonValue(defaultSwapLocale)},
			{Column: "recipe_id", Operator: "in", Value: jsonValue(recipeIDs)},
			{Column: "diet", Operator: "in", Value: jsonValue(diets)},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("loading the protein swaps: %w", err)
	}

	swaps := planning.ShoppingSwaps{}
	for _, row := range rows {
		if swaps[row.RecipeID] == nil {
			swaps[row.RecipeID] = make(map[planning.Diet]map[string]planning.ShoppingSwapItem)
		}
		items := make(map[string]planning.ShoppingSwapItem, len(row.Items))
		for _, item := range row.Items {
			items[item.RecipeIngredientID] = item.ShoppingSwapItem
		}
		swaps[row.RecipeID][row.Diet] = items
	}

	return swaps, nil
}

func (s *Store) loadAliases(ctx context.Context) (map[string]planning.ShoppingIngredient, error) {
	if s.aliases != nil {
		return s.aliases, nil
	}

	rows, err := dataapi.Read[[]struct {
		Item       string `json:"item"`
		Ingredient *struct {
			ID               string `json:"id"`
			Name             string `json:"name"`
			Category         string `json:"category"`
			IsOnShoppingList bool   `json:"on_shopping_list"`
		} `json:"ingredients"`
	}](ctx, s.userID, dataapi.Query{
		Table: "ingredient_aliases", Select: aliasColumns,
		Order: []dataapi.Order{{Column: "item", Ascending: true}},
	})
	if err != nil {
		return nil, fmt.Errorf("loading the ingredient aliases: %w", err)
	}

	aliases := make(map[string]planning.ShoppingIngredient, len(rows))
	for _, row := range rows {
		if row.Ingredient == nil || !slices.Contains(planning.IngredientCategories, row.Ingredient.Category) {
			return nil, fmt.Errorf("alias %q has no ingredient or an unknown category", row.Item)
		}
		aliases[row.Item] = planning.ShoppingIngredient(*row.Ingredient)
	}
	s.aliases = aliases

	return aliases, nil
}

// apply writes the build if the plan is still at basedOnVersion; false means it moved on meanwhile.
func (s *Store) apply(ctx context.Context, planID string, basedOnVersion int64, build planning.ShoppingListBuild) (bool, error) {
	arguments, err := json.Marshal(map[string]any{
		"target_plan_id":   planID,
		"based_on_version": basedOnVersion,
		"items":            build.Items,
		"missing_swaps":    build.MissingSwapCount,
	})
	if err != nil {
		return false, err
	}

	result := dataapi.As(ctx, s.userID, func(ctx context.Context) dataapi.Result {
		return dataapi.Call(ctx, s.writeFunction, arguments)
	})
	if result.Error != nil && result.Error.Message == listChangedMessage {
		return false, nil
	}
	if result.Error != nil {
		return false, fmt.Errorf("saving the shopping list of %s: %s", planID, result.Error.Message)
	}

	return true, nil
}

func jsonValue(value any) json.RawMessage {
	encoded, _ := json.Marshal(value)

	return encoded
}
