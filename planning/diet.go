// Package planning is the meal planning logic the server runs: the plan generator (E4), batches (E3) and the
// constraints of a plan adjustment (I3). It is a port of shared/utils/{planGenerator,seededRandom,diet,slotPicker,
// planAdjustment}.ts, kept step for step, so the same input and seed give the same plan in both; the golden tests
// in generator_test.go hold the two to it.
package planning

import "slices"

type Protein string

type Diet string

type MealType string

const (
	Breakfast MealType = "breakfast"
	Lunch     MealType = "lunch"
	Dinner    MealType = "dinner"
	Snack     MealType = "snack"
)

// MealTypes must match the public.meal_type enum, in order.
var MealTypes = []MealType{Breakfast, Lunch, Dinner, Snack}

var Proteins = []Protein{"egg_dairy", "plant", "fish", "poultry", "pork", "beef", "other_meat"}

// dietLadder: each step lists the proteins it adds; a diet allows those of its own step and every step before it.
var dietLadder = []struct {
	diet Diet
	adds []Protein
}{
	{"vegetarian", []Protein{"egg_dairy", "plant"}},
	{"fish", []Protein{"fish"}},
	{"poultry", []Protein{"poultry"}},
	{"pork", []Protein{"pork"}},
	{"beef", []Protein{"beef"}},
	{"full", []Protein{"other_meat"}},
}

// Diets are the diets of the ladder, from the strictest.
var Diets = func() []Diet {
	diets := make([]Diet, 0, len(dietLadder))
	for _, step := range dietLadder {
		diets = append(diets, step.diet)
	}
	return diets
}()

func AllowedProteins(diet Diet) []Protein {
	var allowed []Protein
	for _, step := range dietLadder {
		allowed = append(allowed, step.adds...)
		if step.diet == diet {
			return allowed
		}
	}

	return nil
}

// IsRecipeCompatible: a recipe fits a diet when the diet allows every one of its main proteins. An untagged recipe
// fits "full" only.
func IsRecipeCompatible(diet Diet, mainProteins []Protein) bool {
	if len(mainProteins) == 0 {
		return diet == "full"
	}

	allowed := AllowedProteins(diet)
	for _, protein := range mainProteins {
		if !slices.Contains(allowed, protein) {
			return false
		}
	}

	return true
}

// VisibleMealTypes are the meal types a plan shows: snacks only when it includes them.
func VisibleMealTypes(includeSnacks bool) []MealType {
	visible := make([]MealType, 0, len(MealTypes))
	for _, mealType := range MealTypes {
		if includeSnacks || mealType != Snack {
			visible = append(visible, mealType)
		}
	}

	return visible
}

func mealTypeIndex(mealType MealType) int {
	return slices.Index(MealTypes, mealType)
}
