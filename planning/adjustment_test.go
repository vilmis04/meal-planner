package planning

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"
)

// testdata/adjustment_golden.json.gz holds random AI answers, plans and batches, and what shared/utils/planAdjustment.ts
// and slotPicker.ts answered before the move to Go.
type adjustmentGolden struct {
	Adjustments []struct {
		Context struct {
			StartDate   string                 `json:"startDate"`
			DayCount    int                    `json:"dayCount"`
			MealTypes   []MealType             `json:"mealTypes"`
			Ingredients []AdjustmentIngredient `json:"ingredients"`
		} `json:"context"`
		Raw        json.RawMessage `json:"raw"`
		Validation struct {
			OK         bool            `json:"ok"`
			Adjustment json.RawMessage `json:"adjustment"`
			Errors     []string        `json:"errors"`
		} `json:"validation"`
		Recipes               []Recipe            `json:"recipes"`
		RecipeIDsByIngredient map[string][]string `json:"recipeIdsByIngredient"`
		Generator             json.RawMessage     `json:"generator"`
		Text                  string              `json:"text"`
		PreviousErrors        []string            `json:"previousErrors"`
		Prompt                string              `json:"prompt"`
	} `json:"adjustments"`
	Batches []struct {
		Slots []struct {
			ID       string   `json:"id"`
			DayIndex int      `json:"dayIndex"`
			MealType MealType `json:"mealType"`
			RecipeID *string  `json:"recipeId"`
			IsLocked bool     `json:"isLocked"`
		} `json:"slots"`
		Recipes []Recipe `json:"recipes"`
		Target  struct {
			ID string `json:"id"`
		} `json:"target"`
		Batch []string `json:"batch"`
	} `json:"batches"`
}

func TestPlanAdjustmentsMatchTheTypeScript(t *testing.T) {
	golden := readAdjustmentGolden(t)

	for index, golden := range golden.Adjustments {
		context := AdjustmentContext(golden.Context)

		if prompt := BuildPlanAdjustmentPrompt(context, golden.Text, golden.PreviousErrors); prompt != golden.Prompt {
			t.Errorf("case %d prompt:\n%s\nwant\n%s", index, prompt, golden.Prompt)
		}

		adjustment, errors := ValidatePlanAdjustment(context, golden.Raw)
		if (len(errors) == 0) != golden.Validation.OK {
			t.Errorf("case %d: valid = %v (%v), want %v (%v)", index, len(errors) == 0, errors, golden.Validation.OK, golden.Validation.Errors)
			continue
		}
		if !golden.Validation.OK {
			// Only the plan checks share wording with the TypeScript; a malformed answer is reported in Go's words.
			if _, parseErrors := parseAdjustmentResponse(golden.Raw); len(parseErrors) == 0 && !slices.Equal(errors, golden.Validation.Errors) {
				t.Errorf("case %d errors = %q, want %q", index, errors, golden.Validation.Errors)
			}
			continue
		}
		assertSameJSON(t, index, "adjustment", adjustment, golden.Validation.Adjustment)

		exclusions, quickMeals := GeneratorConstraints(adjustment.Constraints, context.DayCount, context.MealTypes, golden.Recipes, golden.RecipeIDsByIngredient)
		assertSameJSON(t, index, "generator constraints", map[string]any{"slotExclusions": exclusions, "quickMeals": quickMeals}, golden.Generator)

		if err := ValidateConstraints(adjustment.Constraints); err != nil {
			t.Errorf("case %d: valid constraints refused: %v", index, err)
		}
	}
}

func TestBatchSlotsMatchTheTypeScript(t *testing.T) {
	golden := readAdjustmentGolden(t)

	for index, golden := range golden.Batches {
		slots := make([]PlanSlot, 0, len(golden.Slots))
		var target PlanSlot
		for _, slot := range golden.Slots {
			converted := PlanSlot(slot)
			slots = append(slots, converted)
			if slot.ID == golden.Target.ID {
				target = converted
			}
		}

		var batch []string
		for _, slot := range BatchSlots(slots, golden.Recipes, target) {
			batch = append(batch, slot.ID)
		}
		if !slices.Equal(batch, golden.Batch) {
			t.Errorf("case %d batch = %v, want %v", index, batch, golden.Batch)
		}
	}
}

func readAdjustmentGolden(t *testing.T) adjustmentGolden {
	t.Helper()

	file, err := os.Open("testdata/adjustment_golden.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}

	var golden adjustmentGolden
	if err := json.NewDecoder(reader).Decode(&golden); err != nil {
		t.Fatal(err)
	}

	return golden
}

func assertSameJSON(t *testing.T, index int, label string, got any, want json.RawMessage) {
	t.Helper()

	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var gotValue, wantValue any
	_ = json.Unmarshal(encoded, &gotValue)
	_ = json.Unmarshal(want, &wantValue)
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Errorf("case %d %s = %s\nwant %s", index, label, encoded, want)
	}
}
