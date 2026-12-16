package planning

import (
	"math"
	"slices"
)

// SlotFillNote says why a slot is empty or not filled the ideal way. Stored in meal_plan_slots.fill_note; must match
// the meal_plan_slots_fill_note_supported check.
type SlotFillNote string

const (
	NoteNoRecipeFitsDiets      SlotFillNote = "no_recipe_fits_diets"
	NoteAllRecipesHated        SlotFillNote = "all_recipes_hated"
	NoteRecentlyPlanned        SlotFillNote = "recently_planned"
	NoteRepeatedInPlan         SlotFillNote = "repeated_in_plan"
	NoteNoBatchRecipe          SlotFillNote = "no_batch_recipe"
	NoteNoRecipeFitsAdjustment SlotFillNote = "no_recipe_fits_adjustment"
)

type Rating string

const (
	RatingEnjoy     Rating = "enjoy"
	RatingEnjoyLess Rating = "enjoy_less"
	RatingHate      Rating = "hate"
)

type Recipe struct {
	ID           string    `json:"id"`
	MealType     MealType  `json:"mealType"`
	PortionDays  int       `json:"portionDays"`
	MainProteins []Protein `json:"mainProteins"`
}

type Participant struct {
	UserID string `json:"userId"`
	Diet   Diet   `json:"diet"`
	// Recipe id → this person's rating. Unrated recipes are missing.
	Ratings map[string]Rating `json:"ratings"`
}

type Slot struct {
	DayIndex int      `json:"dayIndex"`
	MealType MealType `json:"mealType"`
	RecipeID *string  `json:"recipeId"`
	// A locked slot is kept as it is; its recipe still counts towards repeats and the day's proteins.
	IsLocked bool `json:"isLocked"`
}

// RecipeLastUse is the last date a recipe was planned in another plan of the same people, before this plan starts.
type RecipeLastUse struct {
	RecipeID      string `json:"recipeId"`
	LastPlannedOn string `json:"lastPlannedOn"`
}

type PlannedMeal struct {
	DayIndex int      `json:"dayIndex"`
	MealType MealType `json:"mealType"`
}

type SlotRecipeExclusion struct {
	DayIndex  int      `json:"dayIndex"`
	MealType  MealType `json:"mealType"`
	RecipeIDs []string `json:"recipeIds"`
}

type GenerationInput struct {
	StartDate string `json:"startDate"`
	DayCount  int    `json:"dayCount"`
	// The meal types to fill; skipped snacks are left out.
	MealTypes []MealType `json:"mealTypes"`
	Slots     []Slot     `json:"slots"`
	// ISO weekdays (1 = Monday) whose lunch and dinner get batch recipes first.
	Workdays     []int         `json:"workdays"`
	Recipes      []Recipe      `json:"recipes"`
	Participants []Participant `json:"participants"`
	// Recipe id → the diets a ready protein swap exists for (D2). Such a recipe fits those diets too.
	SwapDiets    map[string][]Diet `json:"swapDiets"`
	History      []RecipeLastUse   `json:"history"`
	CooldownDays int               `json:"cooldownDays"`
	// Recipes the open slots must not get: a swap (E5) leaves out the recipe it replaces.
	ExcludedRecipeIDs []string `json:"excludedRecipeIds,omitempty"`
	// Recipes particular open slots must not get, from a plan adjustment (I3). Never relaxed.
	SlotExclusions []SlotRecipeExclusion `json:"slotExclusions,omitempty"`
	// Lunches and dinners a plan adjustment asks to be quick: planned like a workday's.
	QuickMeals []PlannedMeal `json:"quickMeals,omitempty"`
	Seed       uint32        `json:"seed"`
}

type SlotAssignment struct {
	DayIndex int           `json:"dayIndex"`
	MealType MealType      `json:"mealType"`
	RecipeID *string       `json:"recipeId"`
	Note     *SlotFillNote `json:"note"`
}

const (
	// A batch counts once; a 14-day plan may hold a recipe twice.
	maxUsesPerWeek = 1
	// Each participant who enjoys a recipe adds the base weight once more: one fan doubles it, two triple it.
	enjoyBonus = 1.0
	// Each participant who enjoys a recipe less halves its weight: a weak penalty, never an exclusion.
	enjoyLessFactor = 0.5
	// A recipe that needs a protein swap for someone is cooked twice over, so it is less likely than one that fits.
	swapFactor = 0.5
	// The same meat or fish twice in a day is less likely.
	sameDayProteinFactor = 0.5
	// A batch recipe used for a single day leaves food over, so it is less likely in a single slot.
	leftoverFactor = 0.3
	// Each time a recipe is already in this plan halves its weight.
	repeatFactor = 0.5
	// Right after its rest a recipe has this share of its weight, rising evenly to the full weight over the next
	// cooldownDays days.
	cooldownRecoveryStart = 0.5

	// What laying out a day costs in cooking effort (planSpans).
	singleWorkdayCost       = 2.0
	batchFromWorkdayCost    = 1.0
	batchWithoutWorkdayCost = 0.01
)

// BatchMealTypes: only lunch and dinner are cooked in batches.
var BatchMealTypes = []MealType{Lunch, Dinner}

// Egg, dairy and plants are in most meals, so only meat and fish count for "the same protein twice a day".
var varietyProteins = map[Protein]bool{"fish": true, "poultry": true, "pork": true, "beef": true, "other_meat": true}

type candidate struct {
	recipe Recipe
	// It breaks a participant's diet, and a stored protein swap fixes that.
	needsSwap bool
}

type recipePool struct {
	// Recipes of the meal type that fit every participant's diet (with a swap where needed), in id order.
	fitting []candidate
	// Of those, the ones no participant hates.
	allowed []candidate
}

type span struct {
	mealType MealType
	days     []int
}

type single struct {
	mealType MealType
	dayIndex int
	// Laid out as part of a batch that found no batch recipe.
	isSplitBatch bool
}

type slotKey struct {
	dayIndex int
	mealType MealType
}

// GenerateMealPlan fills a plan's open slots by rules and a seeded weighted random choice (E4), deterministically:
// the same input and seed always give the same plan. See shared/utils/planGenerator.ts for the rules.
func GenerateMealPlan(input GenerationInput) []SlotAssignment {
	g := newGenerator(input)
	g.placeLockedSlots()

	openSlots := make([]Slot, 0, len(input.Slots))
	for _, slot := range input.Slots {
		if !slot.IsLocked && slices.Contains(input.MealTypes, slot.MealType) && slot.DayIndex < input.DayCount {
			openSlots = append(openSlots, slot)
		}
	}
	slices.SortStableFunc(openSlots, func(first, second Slot) int {
		return compareSlots(first.DayIndex, first.MealType, second.DayIndex, second.MealType)
	})

	var batchSpans []span
	var singles []single
	for _, mealType := range input.MealTypes {
		var openDays []int
		for _, slot := range openSlots {
			if slot.MealType == mealType {
				openDays = append(openDays, slot.DayIndex)
			}
		}

		var spans [][]int
		if slices.Contains(BatchMealTypes, mealType) {
			spans = planSpans(openDays, func(dayIndex int) bool { return g.isWorkMeal(dayIndex, mealType) })
		} else {
			for _, day := range openDays {
				spans = append(spans, []int{day})
			}
		}
		for _, days := range spans {
			if len(days) > 1 {
				batchSpans = append(batchSpans, span{mealType: mealType, days: days})
			} else {
				singles = append(singles, single{mealType: mealType, dayIndex: days[0]})
			}
		}
	}

	// Batches first, so the scarce batch recipes go where they save workday cooking...
	slices.SortStableFunc(batchSpans, func(first, second span) int {
		return compareSlots(first.days[0], first.mealType, second.days[0], second.mealType)
	})
	for _, batch := range batchSpans {
		singles = append(singles, g.fillBatch(batch)...)
	}

	slices.SortStableFunc(singles, func(first, second single) int {
		return compareSlots(first.dayIndex, first.mealType, second.dayIndex, second.mealType)
	})
	for _, slot := range singles {
		chosen, note := g.chooseSingle(slot.mealType, slot.dayIndex)
		var recipeID *string
		if chosen != nil {
			g.countUse(chosen.recipe.ID)
			recipeID = &chosen.recipe.ID
		}
		if note == nil && slot.isSplitBatch && g.isWorkMeal(slot.dayIndex, slot.mealType) {
			missedBatch := NoteNoBatchRecipe
			note = &missedBatch
		}
		g.assign(slot.dayIndex, slot.mealType, recipeID, note)
	}

	assignments := make([]SlotAssignment, 0, len(openSlots))
	for _, slot := range openSlots {
		if assignment, ok := g.assignments[slotKey{slot.DayIndex, slot.MealType}]; ok {
			assignments = append(assignments, assignment)
		}
	}

	return assignments
}

type generator struct {
	input        GenerationInput
	random       func() float64
	recipeByID   map[string]Recipe
	workdays     map[int]bool
	quickMeals   map[slotKey]bool
	excludedBy   map[slotKey]map[string]bool
	maxUses      int
	daysSinceUse map[string]int
	planned      map[int]map[MealType]string
	uses         map[string]int
	pools        map[MealType]recipePool
	assignments  map[slotKey]SlotAssignment
}

func newGenerator(input GenerationInput) *generator {
	g := &generator{
		input:        input,
		random:       newSeededRandom(input.Seed),
		recipeByID:   make(map[string]Recipe, len(input.Recipes)),
		workdays:     make(map[int]bool, len(input.Workdays)),
		quickMeals:   make(map[slotKey]bool, len(input.QuickMeals)),
		excludedBy:   make(map[slotKey]map[string]bool),
		maxUses:      maxUsesPerWeek * int(math.Ceil(float64(input.DayCount)/7)),
		daysSinceUse: daysSinceUse(input),
		planned:      make(map[int]map[MealType]string),
		uses:         make(map[string]int),
		pools:        make(map[MealType]recipePool, len(input.MealTypes)),
		assignments:  make(map[slotKey]SlotAssignment),
	}
	for _, recipe := range input.Recipes {
		g.recipeByID[recipe.ID] = recipe
	}
	for _, workday := range input.Workdays {
		g.workdays[workday] = true
	}
	for _, meal := range input.QuickMeals {
		g.quickMeals[slotKey{meal.DayIndex, meal.MealType}] = true
	}
	for _, exclusion := range input.SlotExclusions {
		key := slotKey{exclusion.DayIndex, exclusion.MealType}
		if g.excludedBy[key] == nil {
			g.excludedBy[key] = make(map[string]bool)
		}
		for _, recipeID := range exclusion.RecipeIDs {
			g.excludedBy[key][recipeID] = true
		}
	}
	for _, mealType := range input.MealTypes {
		g.pools[mealType] = recipePoolFor(input, mealType)
	}

	return g
}

// isWorkMeal: a workday's lunch and dinner, or one the adjustment asks to be quick, come from a batch cooked the day
// before.
func (g *generator) isWorkMeal(dayIndex int, mealType MealType) bool {
	return g.workdays[IsoWeekday(AddDays(g.input.StartDate, dayIndex))] || g.quickMeals[slotKey{dayIndex, mealType}]
}

func (g *generator) isExcludedAt(recipeID string, dayIndex int, mealType MealType) bool {
	return g.excludedBy[slotKey{dayIndex, mealType}][recipeID]
}

func (g *generator) plannedAt(dayIndex int, mealType MealType) (string, bool) {
	recipeID, ok := g.planned[dayIndex][mealType]

	return recipeID, ok
}

func (g *generator) place(dayIndex int, mealType MealType, recipeID string) {
	if g.planned[dayIndex] == nil {
		g.planned[dayIndex] = make(map[MealType]string)
	}
	g.planned[dayIndex][mealType] = recipeID
}

func (g *generator) countUse(recipeID string) {
	g.uses[recipeID]++
}

func (g *generator) placeLockedSlots() {
	type lockedSlot struct {
		dayIndex int
		mealType MealType
		recipeID string
	}
	var locked []lockedSlot
	for _, slot := range g.input.Slots {
		if slot.IsLocked && slot.RecipeID != nil {
			locked = append(locked, lockedSlot{slot.DayIndex, slot.MealType, *slot.RecipeID})
		}
	}
	slices.SortStableFunc(locked, func(first, second lockedSlot) int { return first.dayIndex - second.dayIndex })

	for _, slot := range locked {
		// The same recipe in the same meal on consecutive days is one batch.
		if previous, ok := g.plannedAt(slot.dayIndex-1, slot.mealType); !ok || previous != slot.recipeID {
			g.countUse(slot.recipeID)
		}
		g.place(slot.dayIndex, slot.mealType, slot.recipeID)
	}
}

func (g *generator) weight(choice candidate, days []int) float64 {
	recipe := choice.recipe
	fanCount, lukewarmCount := 0, 0
	for _, participant := range g.input.Participants {
		switch participant.Ratings[recipe.ID] {
		case RatingEnjoy:
			fanCount++
		case RatingEnjoyLess:
			lukewarmCount++
		}
	}

	weight := (1 + enjoyBonus*float64(fanCount)) * math.Pow(enjoyLessFactor, float64(lukewarmCount))
	if choice.needsSwap {
		weight *= swapFactor
	}
	daysSince, hasHistory := g.daysSinceUse[recipe.ID]
	weight *= cooldownRecovery(daysSince, hasHistory, g.input.CooldownDays)
	weight *= math.Pow(repeatFactor, float64(g.uses[recipe.ID]))
	if len(days) == 1 && recipe.PortionDays > 1 {
		weight *= leftoverFactor
	}

	proteinsThatDay := make(map[Protein]bool)
	for _, dayIndex := range days {
		for mealType, plannedID := range g.planned[dayIndex] {
			if mealType != recipe.MealType {
				for _, protein := range g.recipeByID[plannedID].MainProteins {
					proteinsThatDay[protein] = true
				}
			}
		}
	}
	for _, protein := range recipe.MainProteins {
		if varietyProteins[protein] && proteinsThatDay[protein] {
			weight *= sameDayProteinFactor
		}
	}

	return weight
}

func (g *generator) isNextToItself(recipeID string, mealType MealType, days []int) bool {
	first, last := days[0], days[len(days)-1]
	before, hasBefore := g.plannedAt(first-1, mealType)
	after, hasAfter := g.plannedAt(last+1, mealType)

	return (hasBefore && before == recipeID) || (hasAfter && after == recipeID)
}

func (g *generator) isResting(recipeID string) bool {
	daysSince, ok := g.daysSinceUse[recipeID]

	return ok && daysSince < g.input.CooldownDays
}

func (g *generator) isFresh(choice candidate, mealType MealType, days []int) bool {
	return !g.isResting(choice.recipe.ID) &&
		g.uses[choice.recipe.ID] < g.maxUses &&
		!g.isNextToItself(choice.recipe.ID, mealType, days)
}

// leastRecent keeps the candidates whose last use is the longest ago: a relaxed cooldown lets those back first.
func (g *generator) leastRecent(candidates []candidate) []candidate {
	longestRest := math.Inf(-1)
	for _, choice := range candidates {
		longestRest = math.Max(longestRest, float64(g.daysSinceUse[choice.recipe.ID]))
	}

	return filter(candidates, func(choice candidate) bool {
		return float64(g.daysSinceUse[choice.recipe.ID]) == longestRest
	})
}

func (g *generator) pick(candidates []candidate, days []int) *candidate {
	chosen, ok := pickWeighted(candidates, func(choice candidate) float64 { return g.weight(choice, days) }, g.random)
	if !ok {
		return nil
	}

	return &chosen
}

func (g *generator) assign(dayIndex int, mealType MealType, recipeID *string, note *SlotFillNote) {
	g.assignments[slotKey{dayIndex, mealType}] = SlotAssignment{DayIndex: dayIndex, MealType: mealType, RecipeID: recipeID, Note: note}
	if recipeID != nil {
		g.place(dayIndex, mealType, *recipeID)
	}
}

// fillBatch gives a batch span a fresh batch recipe, else a resting one (the least recently used), but never one
// this plan already has: with none left its days come back as single days, which relax like any other slot.
func (g *generator) fillBatch(batch span) []single {
	batchCandidates := filter(g.pools[batch.mealType].allowed, func(choice candidate) bool {
		if choice.recipe.PortionDays < len(batch.days) {
			return false
		}
		for _, dayIndex := range batch.days {
			if g.isExcludedAt(choice.recipe.ID, dayIndex, batch.mealType) {
				return false
			}
		}

		return g.uses[choice.recipe.ID] < g.maxUses && !g.isNextToItself(choice.recipe.ID, batch.mealType, batch.days)
	})

	candidates := filter(batchCandidates, func(choice candidate) bool { return !g.isResting(choice.recipe.ID) })
	var note *SlotFillNote
	if len(candidates) == 0 {
		candidates = g.leastRecent(batchCandidates)
		recentlyPlanned := NoteRecentlyPlanned
		note = &recentlyPlanned
	}

	chosen := g.pick(candidates, batch.days)
	if chosen == nil {
		splits := make([]single, 0, len(batch.days))
		for _, dayIndex := range batch.days {
			splits = append(splits, single{mealType: batch.mealType, dayIndex: dayIndex, isSplitBatch: true})
		}

		return splits
	}

	g.countUse(chosen.recipe.ID)
	for _, dayIndex := range batch.days {
		g.assign(dayIndex, batch.mealType, &chosen.recipe.ID, note)
	}

	return nil
}

// chooseSingle runs the relaxation steps for one single-day slot, or says why it stays empty.
func (g *generator) chooseSingle(mealType MealType, dayIndex int) (*candidate, *SlotFillNote) {
	note := func(value SlotFillNote) *SlotFillNote { return &value }
	pool := g.pools[mealType]
	if len(pool.fitting) == 0 {
		return nil, note(NoteNoRecipeFitsDiets)
	}
	if len(pool.allowed) == 0 {
		return nil, note(NoteAllRecipesHated)
	}
	allowed := filter(pool.allowed, func(choice candidate) bool { return !g.isExcludedAt(choice.recipe.ID, dayIndex, mealType) })
	if len(allowed) == 0 {
		return nil, note(NoteNoRecipeFitsAdjustment)
	}
	days := []int{dayIndex}

	if fresh := filter(allowed, func(choice candidate) bool { return g.isFresh(choice, mealType, days) }); len(fresh) > 0 {
		return g.pick(fresh, days), nil
	}

	resting := filter(allowed, func(choice candidate) bool {
		return g.isResting(choice.recipe.ID) && g.uses[choice.recipe.ID] < g.maxUses && !g.isNextToItself(choice.recipe.ID, mealType, days)
	})
	if len(resting) > 0 {
		return g.pick(g.leastRecent(resting), days), note(NoteRecentlyPlanned)
	}

	repeatable := filter(allowed, func(choice candidate) bool { return !g.isNextToItself(choice.recipe.ID, mealType, days) })
	if len(repeatable) == 0 {
		repeatable = allowed
	}
	fewestUses := math.MaxInt
	for _, choice := range repeatable {
		fewestUses = min(fewestUses, g.uses[choice.recipe.ID])
	}
	leastUsed := filter(repeatable, func(choice candidate) bool { return g.uses[choice.recipe.ID] == fewestUses })

	return g.pick(leastUsed, days), note(NoteRepeatedInPlan)
}

func compareSlots(firstDay int, firstMeal MealType, secondDay int, secondMeal MealType) int {
	if firstDay != secondDay {
		return firstDay - secondDay
	}

	return mealTypeIndex(firstMeal) - mealTypeIndex(secondMeal)
}

// daysSinceUse is the days since each recipe was last planned before this plan starts. Uses on or after the start
// date do not count.
func daysSinceUse(input GenerationInput) map[string]int {
	result := make(map[string]int)
	for _, use := range input.History {
		daysSince := DaysBetween(use.LastPlannedOn, input.StartDate)
		known, isKnown := result[use.RecipeID]
		if daysSince > 0 && (!isKnown || daysSince < known) {
			result[use.RecipeID] = daysSince
		}
	}

	return result
}

func cooldownRecovery(daysSince int, hasHistory bool, cooldownDays int) float64 {
	if !hasHistory || cooldownDays <= 0 || daysSince >= 2*cooldownDays {
		return 1
	}
	recovered := math.Max(0, float64(daysSince-cooldownDays)) / float64(cooldownDays)

	return cooldownRecoveryStart + (1-cooldownRecoveryStart)*recovered
}

func recipePoolFor(input GenerationInput, mealType MealType) recipePool {
	excluded := make(map[string]bool, len(input.ExcludedRecipeIDs))
	for _, recipeID := range input.ExcludedRecipeIDs {
		excluded[recipeID] = true
	}

	var pool recipePool
	for _, recipe := range input.Recipes {
		if recipe.MealType != mealType || excluded[recipe.ID] {
			continue
		}
		swapDiets := input.SwapDiets[recipe.ID]
		hasBrokenDiet, isFixable := false, true
		for _, participant := range input.Participants {
			if !IsRecipeCompatible(participant.Diet, recipe.MainProteins) {
				hasBrokenDiet = true
				isFixable = isFixable && slices.Contains(swapDiets, participant.Diet)
			}
		}
		if isFixable {
			pool.fitting = append(pool.fitting, candidate{recipe: recipe, needsSwap: hasBrokenDiet})
		}
	}
	// The input order (whatever the database returned) must not change the result.
	slices.SortStableFunc(pool.fitting, func(first, second candidate) int {
		switch {
		case first.recipe.ID < second.recipe.ID:
			return -1
		case first.recipe.ID > second.recipe.ID:
			return 1
		}

		return 0
	})

	pool.allowed = filter(pool.fitting, func(choice candidate) bool {
		for _, participant := range input.Participants {
			if participant.Ratings[choice.recipe.ID] == RatingHate {
				return false
			}
		}

		return true
	})

	return pool
}

// planSpans splits each run of consecutive open days into 2-day batch spans and single days, at the lowest cooking
// cost on workdays. A Monday-to-Sunday week with Monday to Friday as workdays becomes Mon–Tue, Wed–Thu, Fri–Sat and
// Sun.
func planSpans(openDays []int, isWorkday func(int) bool) [][]int {
	var runs [][]int
	for _, dayIndex := range openDays {
		if len(runs) > 0 {
			run := runs[len(runs)-1]
			if run[len(run)-1] == dayIndex-1 {
				runs[len(runs)-1] = append(run, dayIndex)
				continue
			}
		}
		runs = append(runs, []int{dayIndex})
	}

	batchCost := func(first, second int) float64 {
		if isWorkday(first) {
			return batchFromWorkdayCost
		}
		if isWorkday(second) {
			return 0
		}

		return batchWithoutWorkdayCost
	}

	var spans [][]int
	for _, run := range runs {
		// costFrom[i]: the lowest cost of laying out run[i:]; lengthAt[i]: the span length that achieves it.
		costFrom := make([]float64, len(run)+2)
		lengthAt := make([]int, len(run))
		for i := len(run) - 1; i >= 0; i-- {
			singleCost := costFrom[i+1]
			if isWorkday(run[i]) {
				singleCost += singleWorkdayCost
			}
			pairCost := math.Inf(1)
			if i+1 < len(run) {
				pairCost = batchCost(run[i], run[i+1]) + costFrom[i+2]
			}
			// On a tie the single day wins, which keeps a batch recipe for a day that needs it more.
			lengthAt[i] = 1
			if pairCost < singleCost {
				lengthAt[i] = 2
			}
			costFrom[i] = math.Min(pairCost, singleCost)
		}

		for i := 0; i < len(run); i += lengthAt[i] {
			spans = append(spans, run[i:i+lengthAt[i]])
		}
	}

	return spans
}

func filter[T any](items []T, keep func(T) bool) []T {
	kept := make([]T, 0, len(items))
	for _, item := range items {
		if keep(item) {
			kept = append(kept, item)
		}
	}

	return kept
}
