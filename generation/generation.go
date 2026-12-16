// Package generation generates a plan and swaps a slot: it reads what the rule-based generator needs, runs it and
// writes the result. It serves POST /api/plans/{id}/generate, POST /api/plans/{id}/slots/{slotId}/swap and the
// scheduled plans command.
//
// A locked slot is always kept (a recipe chosen by hand is locked). "fill_empty" also keeps every slot that holds a
// recipe; "regenerate_unlocked" replaces the generated ones. A swap runs the generator on one slot, or on the days of
// its batch, with everything else kept and without the recipe it replaces.
//
// For a person, the plan, recipes and swaps are read as them, so row level security decides whether they may open
// the plan, and apply_meal_plan_generation() writes it. The participants' diets, ratings and other plans are read as
// the service role, through functions only it may call, once the plan read has shown the person can open it.
// Scheduled plans have no person: everything is read as the service role and written with
// write_meal_plan_generation().
package generation

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"

	"app/dataapi"
	"app/planning"
	"app/rls"
)

type Mode string

const (
	ModeFillEmpty          Mode = "fill_empty"
	ModeRegenerateUnlocked Mode = "regenerate_unlocked"
)

type Status string

const (
	StatusGenerated      Status = "generated"
	StatusSwapped        Status = "swapped"
	StatusNotFound       Status = "not-found"
	StatusNothingToFill  Status = "nothing-to-fill"
	StatusAllLocked      Status = "all-locked"
	StatusNoParticipants Status = "no-participants"
	StatusPlanChanged    Status = "plan-changed"
	StatusSlotLocked     Status = "slot-locked"
	StatusNoAlternative  Status = "no-alternative"
)

// historyCooldownMultiple: the history covers the cooldown and the same number of days again, while a rested
// recipe's weight recovers.
const historyCooldownMultiple = 2

const planChangedMessage = "plan_changed"

// Result is what the routes answer: the status, and for a generation or swap its counts and seed.
type Result struct {
	Status           Status `json:"status"`
	FilledCount      int    `json:"filledCount"`
	EmptyCount       int    `json:"emptyCount"`
	CompromisedCount int    `json:"compromisedCount"`
	Seed             uint32 `json:"seed"`
}

// Store reads and writes as one person, or as the service role for scheduled plans.
type Store struct {
	userID string
	// writeFunction is apply_meal_plan_generation for a person, write_meal_plan_generation for the service role.
	writeFunction string
	recipes       []planning.Recipe
	swapDiets     map[string][]planning.Diet
}

// ForUser reads and writes as the signed-in user.
func ForUser(userID string) *Store {
	return &Store{userID: userID, writeFunction: "apply_meal_plan_generation"}
}

// ForService reads and writes as the service role. One store serves a whole run of the scheduled plans command, so
// the recipe library and its swaps are read once.
func ForService() *Store {
	return &Store{writeFunction: "write_meal_plan_generation"}
}

// NewSeed is a random generation seed.
func NewSeed() uint32 {
	var buffer [4]byte
	_, _ = rand.Read(buffer[:])

	return binary.LittleEndian.Uint32(buffer[:])
}

// Generate fills the plan by the generator's rules. constraints, when set, are an adjustment the user confirmed.
func (s *Store) Generate(ctx context.Context, planID string, seed uint32, mode Mode, constraints *planning.PlanConstraints) (Result, error) {
	plan, err := s.loadPlan(ctx, planID)
	if err != nil || plan == nil {
		return Result{Status: StatusNotFound}, err
	}

	mealTypes := planning.VisibleMealTypes(plan.IncludeSnacks)
	slots := make([]planning.Slot, 0, len(plan.Slots))
	hasOpenSlot := false
	for _, slot := range plan.Slots {
		isKept := isSlotLocked(slot) || (mode == ModeFillEmpty && slot.RecipeID != nil)
		slots = append(slots, planning.Slot{DayIndex: slot.DayIndex, MealType: slot.MealType, RecipeID: slot.RecipeID, IsLocked: isKept})
		if !isKept && slices.Contains(mealTypes, slot.MealType) {
			hasOpenSlot = true
		}
	}
	if !hasOpenSlot {
		if mode == ModeFillEmpty {
			return Result{Status: StatusNothingToFill}, nil
		}
		return Result{Status: StatusAllLocked}, nil
	}

	input, err := s.loadInputs(ctx, plan)
	if err != nil {
		return Result{}, err
	}
	if len(input.Participants) == 0 {
		return Result{Status: StatusNoParticipants}, nil
	}

	if constraints != nil {
		recipeIDsByIngredient, err := s.loadIngredientRecipeIDs(ctx, *constraints)
		if err != nil {
			return Result{}, err
		}
		input.SlotExclusions, input.QuickMeals = planning.GeneratorConstraints(*constraints, input.DayCount, input.MealTypes, input.Recipes, recipeIDsByIngredient)
	}
	input.Slots = slots
	input.Seed = seed

	assignments := planning.GenerateMealPlan(input)
	applied, err := s.writeSlots(ctx, s.writeFunction, plan, assignments)
	if err != nil || !applied {
		return Result{Status: StatusPlanChanged}, err
	}

	result := summarize(StatusGenerated, assignments, seed)
	slog.InfoContext(ctx, "meal_plan_generated", "planId", planID, "mode", mode, "isAdjusted", constraints != nil,
		"filledCount", result.FilledCount, "emptyCount", result.EmptyCount, "compromisedCount", result.CompromisedCount, "seed", seed)

	return result, nil
}

// Swap replaces one slot's recipe, and the other days of its batch, with recipes the generator's rules allow.
func (s *Store) Swap(ctx context.Context, planID, slotID string, seed uint32) (Result, error) {
	plan, err := s.loadPlan(ctx, planID)
	if err != nil || plan == nil {
		return Result{Status: StatusNotFound}, err
	}
	index := slices.IndexFunc(plan.Slots, func(slot planning.PlanSlot) bool { return slot.ID == slotID })
	if index < 0 {
		return Result{Status: StatusNotFound}, nil
	}
	target := plan.Slots[index]
	if isSlotLocked(target) {
		return Result{Status: StatusSlotLocked}, nil
	}

	input, err := s.loadInputs(ctx, plan)
	if err != nil {
		return Result{}, err
	}
	if len(input.Participants) == 0 {
		return Result{Status: StatusNoParticipants}, nil
	}

	// A batch is cooked once, so its days are swapped together; a day someone locked stays.
	swapped := make(map[string]bool)
	excludedRecipeIDs := []string{}
	for _, slot := range planning.BatchSlots(plan.Slots, input.Recipes, target) {
		if isSlotLocked(slot) {
			continue
		}
		swapped[slot.ID] = true
		if slot.RecipeID != nil {
			excludedRecipeIDs = append(excludedRecipeIDs, *slot.RecipeID)
		}
	}
	for _, slot := range plan.Slots {
		input.Slots = append(input.Slots, planning.Slot{DayIndex: slot.DayIndex, MealType: slot.MealType, RecipeID: slot.RecipeID, IsLocked: !swapped[slot.ID]})
	}
	input.ExcludedRecipeIDs = excludedRecipeIDs
	input.Seed = seed

	assignments := planning.GenerateMealPlan(input)
	if !slices.ContainsFunc(assignments, func(assignment planning.SlotAssignment) bool { return assignment.RecipeID != nil }) {
		return Result{Status: StatusNoAlternative}, nil
	}

	applied, err := s.writeSlots(ctx, "apply_meal_plan_swap", plan, assignments)
	if err != nil || !applied {
		return Result{Status: StatusPlanChanged}, err
	}

	result := summarize(StatusSwapped, assignments, seed)
	slog.InfoContext(ctx, "meal_plan_slot_swapped", "planId", planID, "slotId", slotID,
		"filledCount", result.FilledCount, "emptyCount", result.EmptyCount, "compromisedCount", result.CompromisedCount, "seed", seed)

	return result, nil
}

type storedPlan struct {
	ID            string              `json:"id"`
	Kind          string              `json:"kind"`
	StartDate     string              `json:"start_date"`
	DayCount      int                 `json:"day_count"`
	IncludeSnacks bool                `json:"include_snacks"`
	Workdays      []int               `json:"workdays"`
	CooldownDays  int                 `json:"cooldown_days"`
	Slots         []planning.PlanSlot `json:"meal_plan_slots"`
}

const planColumns = "id, kind, start_date, day_count, include_snacks, workdays, cooldown_days, meal_plan_slots(id, day_index, meal_type, recipe_id, is_locked)"

func (s *Store) loadPlan(ctx context.Context, planID string) (*storedPlan, error) {
	plan, err := read[*storedPlan](ctx, s, dataapi.Query{
		Table:   "meal_plans",
		Select:  planColumns,
		Filters: []dataapi.Filter{equals("id", planID)},
		Single:  "maybe",
	})
	if err != nil {
		return nil, fmt.Errorf("loading plan %s: %w", planID, err)
	}
	if plan != nil {
		if err := validatePlan(*plan); err != nil {
			return nil, fmt.Errorf("plan %s: %w", planID, err)
		}
	}

	return plan, nil
}

// loadInputs reads everything the generator needs except the slots and the seed.
func (s *Store) loadInputs(ctx context.Context, plan *storedPlan) (planning.GenerationInput, error) {
	if err := s.loadLibrary(ctx); err != nil {
		return planning.GenerationInput{}, err
	}

	participants, history, err := loadPeople(ctx, plan.ID, plan.CooldownDays*historyCooldownMultiple)
	if err != nil {
		return planning.GenerationInput{}, err
	}

	return planning.GenerationInput{
		StartDate:    plan.StartDate,
		DayCount:     plan.DayCount,
		MealTypes:    planning.VisibleMealTypes(plan.IncludeSnacks),
		Workdays:     plan.Workdays,
		Recipes:      s.recipes,
		Participants: participants,
		SwapDiets:    s.swapDiets,
		History:      history,
		CooldownDays: plan.CooldownDays,
	}, nil
}

func (s *Store) loadLibrary(ctx context.Context) error {
	if s.recipes != nil {
		return nil
	}

	type recipeRow struct {
		ID           string             `json:"id"`
		MealType     planning.MealType  `json:"meal_type"`
		PortionDays  int                `json:"portion_days"`
		MainProteins []planning.Protein `json:"main_proteins"`
	}
	rows, err := read[[]recipeRow](ctx, s, dataapi.Query{
		Table:  "recipes",
		Select: "id, meal_type, portion_days, main_proteins",
		Order:  []dataapi.Order{{Column: "id", Ascending: true}},
	})
	if err != nil {
		return fmt.Errorf("loading recipes: %w", err)
	}
	recipes := make([]planning.Recipe, 0, len(rows))
	for _, row := range rows {
		if row.PortionDays < 1 || !slices.Contains(planning.MealTypes, row.MealType) {
			return fmt.Errorf("recipe %s has an invalid meal type or portion days", row.ID)
		}
		recipes = append(recipes, planning.Recipe(row))
	}

	// Row level security shows ready swaps only; the filter says so too.
	type swapRow struct {
		RecipeID string        `json:"recipe_id"`
		Diet     planning.Diet `json:"diet"`
	}
	swaps, err := read[[]swapRow](ctx, s, dataapi.Query{
		Table:   "recipe_protein_swaps",
		Select:  "id, recipe_id, diet",
		Filters: []dataapi.Filter{equals("status", "ready")},
		Order:   []dataapi.Order{{Column: "id", Ascending: true}},
	})
	if err != nil {
		return fmt.Errorf("loading swaps: %w", err)
	}
	swapDiets := make(map[string][]planning.Diet)
	for _, swap := range swaps {
		if !slices.Contains(swapDiets[swap.RecipeID], swap.Diet) {
			swapDiets[swap.RecipeID] = append(swapDiets[swap.RecipeID], swap.Diet)
		}
	}

	s.recipes, s.swapDiets = recipes, swapDiets

	return nil
}

// loadPeople reads the participants with their ratings, and the recipes planned recently, as the service role.
func loadPeople(ctx context.Context, planID string, lookbackDays int) ([]planning.Participant, []planning.RecipeLastUse, error) {
	type participantRow struct {
		UserID string        `json:"user_id"`
		Diet   planning.Diet `json:"diet"`
	}
	type ratingRow struct {
		UserID   string          `json:"user_id"`
		RecipeID string          `json:"recipe_id"`
		Rating   planning.Rating `json:"rating"`
	}
	type historyRow struct {
		RecipeID      string `json:"recipe_id"`
		LastPlannedOn string `json:"last_planned_on"`
	}

	var participantRows []participantRow
	var ratingRows []ratingRow
	var historyRows []historyRow
	err := rls.AsService(ctx, func(ctx context.Context) error {
		target := `{"target_plan_id":` + jsonText(planID) + `}`
		var err error
		if participantRows, err = dataapi.Rows[[]participantRow](dataapi.Call(ctx, "meal_plan_generation_participants", json.RawMessage(target))); err != nil {
			return fmt.Errorf("loading the participants of %s: %w", planID, err)
		}
		if ratingRows, err = dataapi.Rows[[]ratingRow](dataapi.Call(ctx, "meal_plan_participant_ratings", json.RawMessage(target))); err != nil {
			return fmt.Errorf("loading the ratings for %s: %w", planID, err)
		}
		arguments := fmt.Sprintf(`{"target_plan_id":%s,"lookback_days":%d}`, jsonText(planID), lookbackDays)
		if historyRows, err = dataapi.Rows[[]historyRow](dataapi.Call(ctx, "meal_plan_recipe_history", json.RawMessage(arguments))); err != nil {
			return fmt.Errorf("loading the plan history for %s: %w", planID, err)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	ratingsByUser := make(map[string]map[string]planning.Rating)
	for _, row := range ratingRows {
		if ratingsByUser[row.UserID] == nil {
			ratingsByUser[row.UserID] = make(map[string]planning.Rating)
		}
		ratingsByUser[row.UserID][row.RecipeID] = row.Rating
	}
	participants := make([]planning.Participant, 0, len(participantRows))
	for _, row := range participantRows {
		ratings := ratingsByUser[row.UserID]
		if ratings == nil {
			ratings = map[string]planning.Rating{}
		}
		participants = append(participants, planning.Participant{UserID: row.UserID, Diet: row.Diet, Ratings: ratings})
	}
	history := make([]planning.RecipeLastUse, 0, len(historyRows))
	for _, row := range historyRows {
		if !planning.IsISODate(row.LastPlannedOn) {
			return nil, nil, fmt.Errorf("history of %s has an invalid date %q", planID, row.LastPlannedOn)
		}
		history = append(history, planning.RecipeLastUse(row))
	}

	return participants, history, nil
}

// loadIngredientRecipeIDs finds, for each ingredient the constraints exclude, the recipes that use it (by its
// aliases, as the shopping list matches them).
func (s *Store) loadIngredientRecipeIDs(ctx context.Context, constraints planning.PlanConstraints) (map[string][]string, error) {
	var ingredientIDs []string
	for _, rule := range constraints.ExcludedIngredients {
		if !slices.Contains(ingredientIDs, rule.IngredientID) {
			ingredientIDs = append(ingredientIDs, rule.IngredientID)
		}
	}
	recipeIDsByIngredient := make(map[string][]string)
	if len(ingredientIDs) == 0 {
		return recipeIDsByIngredient, nil
	}

	type aliasRow struct {
		Item         string `json:"item"`
		IngredientID string `json:"ingredient_id"`
	}
	aliases, err := read[[]aliasRow](ctx, s, dataapi.Query{
		Table: "ingredient_aliases", Select: "item, ingredient_id",
		Filters: []dataapi.Filter{{Column: "ingredient_id", Operator: "in", Value: jsonArray(ingredientIDs)}},
	})
	if err != nil {
		return nil, fmt.Errorf("loading ingredient aliases: %w", err)
	}
	ingredientIDByItem := make(map[string]string, len(aliases))
	items := make([]string, 0, len(aliases))
	for _, alias := range aliases {
		ingredientIDByItem[alias.Item] = alias.IngredientID
		items = append(items, alias.Item)
	}
	if len(items) == 0 {
		return recipeIDsByIngredient, nil
	}

	type useRow struct {
		RecipeID string `json:"recipe_id"`
		Item     string `json:"item"`
	}
	uses, err := read[[]useRow](ctx, s, dataapi.Query{
		Table: "recipe_ingredients", Select: "recipe_id, item",
		Filters: []dataapi.Filter{{Column: "item", Operator: "in", Value: jsonArray(items)}},
	})
	if err != nil {
		return nil, fmt.Errorf("loading the recipes that use ingredients: %w", err)
	}
	for _, use := range uses {
		ingredientID, ok := ingredientIDByItem[use.Item]
		if ok && !slices.Contains(recipeIDsByIngredient[ingredientID], use.RecipeID) {
			recipeIDsByIngredient[ingredientID] = append(recipeIDsByIngredient[ingredientID], use.RecipeID)
		}
	}

	return recipeIDsByIngredient, nil
}

type slotWrite struct {
	DayIndex         int                    `json:"day_index"`
	MealType         planning.MealType      `json:"meal_type"`
	RecipeID         *string                `json:"recipe_id"`
	Note             *planning.SlotFillNote `json:"note"`
	PreviousRecipeID *string                `json:"previous_recipe_id"`
}

// writeSlots writes generated slots, each with the recipe its slot held when the plan was read, so a slot changed
// meanwhile refuses the whole write; false means it was refused.
func (s *Store) writeSlots(ctx context.Context, function string, plan *storedPlan, assignments []planning.SlotAssignment) (bool, error) {
	type slotKey struct {
		dayIndex int
		mealType planning.MealType
	}
	previous := make(map[slotKey]*string, len(plan.Slots))
	for _, slot := range plan.Slots {
		previous[slotKey{slot.DayIndex, slot.MealType}] = slot.RecipeID
	}
	writes := make([]slotWrite, 0, len(assignments))
	for _, assignment := range assignments {
		writes = append(writes, slotWrite{
			DayIndex: assignment.DayIndex, MealType: assignment.MealType, RecipeID: assignment.RecipeID, Note: assignment.Note,
			PreviousRecipeID: previous[slotKey{assignment.DayIndex, assignment.MealType}],
		})
	}
	arguments, err := json.Marshal(map[string]any{"target_plan_id": plan.ID, "assignments": writes})
	if err != nil {
		return false, err
	}

	result := s.answer(ctx, func(ctx context.Context) dataapi.Result { return dataapi.Call(ctx, function, arguments) })
	if result.Error != nil && result.Error.Message == planChangedMessage {
		return false, nil
	}
	if result.Error != nil {
		return false, fmt.Errorf("saving the generated plan %s: %s", plan.ID, result.Error.Message)
	}

	return true, nil
}

// answer runs one gateway request in a transaction of its own, as the store's person or the service role.
func (s *Store) answer(ctx context.Context, answer func(context.Context) dataapi.Result) dataapi.Result {
	return dataapi.As(ctx, s.userID, answer)
}

func read[T any](ctx context.Context, s *Store, query dataapi.Query) (T, error) {
	return dataapi.Read[T](ctx, s.userID, query)
}

// isSlotLocked: a slot whose recipe was deleted from the library is open again, whatever its lock says.
func isSlotLocked(slot planning.PlanSlot) bool {
	return slot.IsLocked && slot.RecipeID != nil
}

func validatePlan(plan storedPlan) error {
	switch {
	case !planning.IsISODate(plan.StartDate):
		return fmt.Errorf("invalid start date %q", plan.StartDate)
	case plan.DayCount < planning.PlanDayCountMin || plan.DayCount > planning.PlanDayCountMax:
		return fmt.Errorf("invalid day count %d", plan.DayCount)
	case plan.CooldownDays < 0 || plan.CooldownDays > planning.CooldownDaysMax:
		return fmt.Errorf("invalid cooldown %d", plan.CooldownDays)
	}
	for _, weekday := range plan.Workdays {
		if weekday < 1 || weekday > 7 {
			return fmt.Errorf("invalid workday %d", weekday)
		}
	}
	for _, slot := range plan.Slots {
		if slot.DayIndex < 0 || !slices.Contains(planning.MealTypes, slot.MealType) {
			return fmt.Errorf("invalid slot %s", slot.ID)
		}
	}

	return nil
}

func summarize(status Status, assignments []planning.SlotAssignment, seed uint32) Result {
	result := Result{Status: status, Seed: seed}
	for _, assignment := range assignments {
		switch {
		case assignment.RecipeID == nil:
			result.EmptyCount++
		case assignment.Note != nil:
			result.FilledCount++
			result.CompromisedCount++
		default:
			result.FilledCount++
		}
	}

	return result
}

func equals(column, value string) dataapi.Filter {
	return dataapi.Filter{Column: column, Operator: "eq", Value: json.RawMessage(jsonText(value))}
}

func jsonText(value string) string {
	encoded, _ := json.Marshal(value)

	return string(encoded)
}

func jsonArray(values []string) json.RawMessage {
	encoded, _ := json.Marshal(values)

	return encoded
}
