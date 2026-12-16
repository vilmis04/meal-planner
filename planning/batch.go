package planning

import "slices"

// PlanSlot is a slot as the plan stores it.
type PlanSlot struct {
	ID       string   `json:"id"`
	DayIndex int      `json:"day_index"`
	MealType MealType `json:"meal_type"`
	RecipeID *string  `json:"recipe_id"`
	IsLocked bool     `json:"is_locked"`
}

// BatchSlots are the slots of the batch slot belongs to (the consecutive days of one meal type that hold the same
// recipe, up to its portion days), in day order; a slot outside a batch is its own.
func BatchSlots(slots []PlanSlot, recipes []Recipe, slot PlanSlot) []PlanSlot {
	first, last, isInBatch := batchDayRange(slots, recipes, slot)
	if !isInBatch {
		return []PlanSlot{slot}
	}

	var batch []PlanSlot
	for _, candidate := range slots {
		if candidate.MealType == slot.MealType && candidate.DayIndex >= first && candidate.DayIndex <= last {
			batch = append(batch, candidate)
		}
	}
	slices.SortStableFunc(batch, func(a, b PlanSlot) int { return a.DayIndex - b.DayIndex })

	return batch
}

// batchDayRange is the first and last day of slot's batch, grouped as the plan page shows batches.
func batchDayRange(slots []PlanSlot, recipes []Recipe, slot PlanSlot) (int, int, bool) {
	portionDaysByID := make(map[string]int, len(recipes))
	for _, recipe := range recipes {
		portionDaysByID[recipe.ID] = recipe.PortionDays
	}

	var mealSlots []PlanSlot
	for _, candidate := range slots {
		if candidate.MealType == slot.MealType {
			mealSlots = append(mealSlots, candidate)
		}
	}
	slices.SortStableFunc(mealSlots, func(a, b PlanSlot) int { return a.DayIndex - b.DayIndex })

	for groupStart := 0; groupStart < len(mealSlots); {
		first := mealSlots[groupStart]
		portionDays := 1
		if first.RecipeID != nil {
			if days, ok := portionDaysByID[*first.RecipeID]; ok {
				portionDays = days
			}
		}

		groupEnd := groupStart + 1
		for groupEnd < len(mealSlots) &&
			groupEnd-groupStart < portionDays &&
			sameRecipe(mealSlots[groupEnd].RecipeID, first.RecipeID) &&
			mealSlots[groupEnd].DayIndex == mealSlots[groupEnd-1].DayIndex+1 {
			groupEnd++
		}

		group := mealSlots[groupStart:groupEnd]
		if len(group) > 1 && slices.ContainsFunc(group, func(member PlanSlot) bool { return member.ID == slot.ID }) {
			return group[0].DayIndex, group[len(group)-1].DayIndex, true
		}
		groupStart = groupEnd
	}

	return 0, 0, false
}

func sameRecipe(first, second *string) bool {
	if first == nil || second == nil {
		return first == nil && second == nil
	}

	return *first == *second
}
