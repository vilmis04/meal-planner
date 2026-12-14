package planning

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// testdata/generator_golden.json.gz holds 150 random inputs and the plans shared/utils/planGenerator.ts made of them
// before the move to Go: the port must make the same plans, seed for seed.
func TestTheGeneratorMakesTheSamePlansAsBeforeThePort(t *testing.T) {
	file, err := os.Open("testdata/generator_golden.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}

	var cases []struct {
		Input  GenerationInput  `json:"input"`
		Output []SlotAssignment `json:"output"`
	}
	if err := json.NewDecoder(reader).Decode(&cases); err != nil {
		t.Fatal(err)
	}

	for index, golden := range cases {
		got := GenerateMealPlan(golden.Input)
		if len(got) == 0 && len(golden.Output) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, golden.Output) {
			t.Errorf("case %d (seed %d): got %s\nwant %s", index, golden.Input.Seed, describe(got), describe(golden.Output))
		}
	}
}

func TestPlanSpansKeepWorkdaysInBatches(t *testing.T) {
	// 2026-11-09 is a Monday; workdays Monday to Friday.
	isWorkday := func(dayIndex int) bool { return IsoWeekday(AddDays("2026-11-09", dayIndex)) <= 5 }

	got := planSpans([]int{0, 1, 2, 3, 4, 5, 6}, isWorkday)

	want := [][]int{{0, 1}, {2, 3}, {4, 5}, {6}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("spans = %v, want %v", got, want)
	}
}

func TestTheSeededRandomMatchesMulberry32(t *testing.T) {
	random := newSeededRandom(1)

	// The first numbers shared/utils/seededRandom.ts gives for seed 1.
	want := []float64{0.6270739405881613, 0.002735721180215478, 0.5274470399599522}
	for index, expected := range want {
		if got := random(); got != expected {
			t.Fatalf("number %d = %v, want %v", index, got, expected)
		}
	}
}

func describe(assignments []SlotAssignment) string {
	encoded, _ := json.Marshal(assignments)

	return string(encoded)
}
