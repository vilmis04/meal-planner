package swaps

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"app/planning"
)

// testdata/source_hash_golden.json holds seeded recipes (and one with HTML characters and a tiny amount) with the
// hash the Nuxt server's proteinSwapService.ts computed: stored swaps stay fresh only if the port hashes the same.
func TestSourceHashMatchesTheTypeScript(t *testing.T) {
	data, err := os.ReadFile("testdata/source_hash_golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Recipe struct {
			ID           string       `json:"id"`
			MainProteins []string     `json:"main_proteins"`
			Ingredients  []Ingredient `json:"ingredients"`
		} `json:"recipe"`
		Hash string `json:"hash"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}

	for _, golden := range cases {
		recipe := Recipe{ID: golden.Recipe.ID, Ingredients: golden.Recipe.Ingredients}
		for _, protein := range golden.Recipe.MainProteins {
			recipe.MainProteins = append(recipe.MainProteins, planning.Protein(protein))
		}
		slices.SortStableFunc(recipe.Ingredients, func(a, b Ingredient) int { return a.Position - b.Position })

		if got := SourceHash(recipe); got != golden.Hash {
			t.Errorf("recipe %s: hash %s, want %s", golden.Recipe.ID, got, golden.Hash)
		}
	}
}
