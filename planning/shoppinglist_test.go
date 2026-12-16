package planning

import (
	"compress/gzip"
	"encoding/json"
	"math"
	"os"
	"reflect"
	"testing"
)

// testdata/shopping_list_golden.json.gz holds 120 random inputs and the lists shared/utils/shoppingList.ts built of
// them before the move to Go: the port must build the same lines, amounts and missing swaps.
func TestTheShoppingListIsBuiltAsBeforeThePort(t *testing.T) {
	file, err := os.Open("testdata/shopping_list_golden.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}

	type goldenItem struct {
		Key          string   `json:"key"`
		IngredientID *string  `json:"ingredientId"`
		Name         string   `json:"name"`
		Category     string   `json:"category"`
		Amount       *float64 `json:"amount"`
		Unit         *string  `json:"unit"`
		IsExtra      bool     `json:"isExtra"`
		SwappedFor   []string `json:"swappedFor"`
	}
	var cases []struct {
		Input struct {
			Slots []struct {
				MealType MealType `json:"mealType"`
				RecipeID *string  `json:"recipeId"`
			} `json:"slots"`
			IncludeSnacks bool `json:"includeSnacks"`
			SnacksOnList  bool `json:"snacksOnList"`
			Participants  []struct {
				UserID string `json:"userId"`
				Diet   Diet   `json:"diet"`
			} `json:"participants"`
			Recipes []struct {
				ID           string                     `json:"id"`
				PortionDays  int                        `json:"portionDays"`
				MainProteins []Protein                  `json:"mainProteins"`
				Ingredients  []ShoppingRecipeIngredient `json:"ingredients"`
			} `json:"recipes"`
			Swaps   [][2]json.RawMessage `json:"swaps"`
			Aliases [][2]json.RawMessage `json:"aliases"`
		} `json:"input"`
		Output struct {
			Items            []goldenItem `json:"items"`
			MissingSwapCount int          `json:"missingSwapCount"`
		} `json:"output"`
	}
	if err := json.NewDecoder(reader).Decode(&cases); err != nil {
		t.Fatal(err)
	}

	for index, golden := range cases {
		input := ShoppingListInput{
			IncludeSnacks: golden.Input.IncludeSnacks,
			SnacksOnList:  golden.Input.SnacksOnList,
			Recipes:       map[string]ShoppingRecipe{},
			Swaps:         ShoppingSwaps{},
			Aliases:       map[string]ShoppingIngredient{},
		}
		for _, slot := range golden.Input.Slots {
			input.Slots = append(input.Slots, ShoppingSlot{MealType: slot.MealType, RecipeID: slot.RecipeID})
		}
		for _, participant := range golden.Input.Participants {
			input.Participants = append(input.Participants, ShoppingParticipant{UserID: participant.UserID, Diet: participant.Diet})
		}
		for _, recipe := range golden.Input.Recipes {
			input.Recipes[recipe.ID] = ShoppingRecipe{ID: recipe.ID, PortionDays: recipe.PortionDays, MainProteins: recipe.MainProteins, Ingredients: recipe.Ingredients}
		}
		for _, entry := range golden.Input.Swaps {
			var recipeID string
			var byDiet [][2]json.RawMessage
			mustDecode(t, entry[0], &recipeID)
			mustDecode(t, entry[1], &byDiet)
			input.Swaps[recipeID] = map[Diet]map[string]ShoppingSwapItem{}
			for _, dietEntry := range byDiet {
				var diet Diet
				var items [][2]json.RawMessage
				mustDecode(t, dietEntry[0], &diet)
				mustDecode(t, dietEntry[1], &items)
				replacements := map[string]ShoppingSwapItem{}
				for _, item := range items {
					var ingredientID string
					var replacement ShoppingSwapItem
					mustDecode(t, item[0], &ingredientID)
					mustDecode(t, item[1], &replacement)
					replacements[ingredientID] = replacement
				}
				input.Swaps[recipeID][diet] = replacements
			}
		}
		for _, entry := range golden.Input.Aliases {
			var item string
			var ingredient struct {
				ID               string `json:"id"`
				Name             string `json:"name"`
				Category         string `json:"category"`
				IsOnShoppingList bool   `json:"isOnShoppingList"`
			}
			mustDecode(t, entry[0], &item)
			mustDecode(t, entry[1], &ingredient)
			input.Aliases[item] = ShoppingIngredient(ingredient)
		}

		got := BuildShoppingList(input)

		if got.MissingSwapCount != golden.Output.MissingSwapCount {
			t.Errorf("case %d: missing swaps = %d, want %d", index, got.MissingSwapCount, golden.Output.MissingSwapCount)
		}
		gotItems := make([]goldenItem, 0, len(got.Items))
		for _, item := range got.Items {
			gotItems = append(gotItems, goldenItem{item.Key, item.IngredientID, item.Name, item.Category, item.Amount, item.Unit, item.IsExtra, item.SwappedFor})
		}
		wantItems := golden.Output.Items
		if wantItems == nil {
			wantItems = []goldenItem{}
		}
		if !reflect.DeepEqual(gotItems, wantItems) {
			got, _ := json.Marshal(gotItems)
			want, _ := json.Marshal(wantItems)
			t.Errorf("case %d:\n got %s\nwant %s", index, got, want)
		}
	}
}

func TestToBaseQuantityTurnsKilogramsIntoGrams(t *testing.T) {
	amount, unit := ToBaseQuantity(1.255, " KG ")

	if math.Abs(amount-1255) > 1e-9 || unit != "g" {
		t.Fatalf("got %v %s, want 1255 g", amount, unit)
	}
}

func mustDecode(t *testing.T, raw json.RawMessage, target any) {
	t.Helper()
	if err := json.Unmarshal(raw, target); err != nil {
		t.Fatal(err)
	}
}
