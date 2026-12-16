package planning

import (
	"maps"
	"math"
	"slices"
	"strings"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// IngredientCategories in the order of a walk through a shop; must match the ingredients_category_supported check.
var IngredientCategories = []string{
	"fruit_and_vegetables", "meat_and_fish", "dairy_and_eggs", "grains_and_bread", "pantry", "frozen", "other",
}

const (
	// Where an item without an alias goes until it is mapped (G1's report lists it).
	unmappedCategory = "other"
	// shopping_items.amount is numeric(12, 2).
	amountFractionDigits = 2
	smallestAmount       = 0.01
	// recipe_ingredients.amount is numeric(8, 2); a sum of such amounts needs no more.
	baseFractionDigits = 2
)

var (
	unitConversions = []struct {
		unit     string
		baseUnit string
		factor   float64
	}{
		{"kg", "g", 1000},
		{"l", "ml", 1000},
	}
	// Other spellings of a unit, after trimming and lower-casing.
	unitSpellings = map[string]string{"vnt": "vnt.", "galvos": "galva"}
)

type ShoppingSlot struct {
	MealType MealType
	RecipeID *string
}

type ShoppingParticipant struct {
	UserID string
	Diet   Diet
}

// ShoppingRecipeIngredient is one line of a recipe, per one person's portion over the recipe's PortionDays. Amount
// and Unit are nil for "to taste".
type ShoppingRecipeIngredient struct {
	ID     string   `json:"id"`
	Item   string   `json:"item"`
	Amount *float64 `json:"amount"`
	Unit   *string  `json:"unit"`
}

type ShoppingRecipe struct {
	ID           string                     `json:"id"`
	PortionDays  int                        `json:"portion_days"`
	MainProteins []Protein                  `json:"main_proteins"`
	Ingredients  []ShoppingRecipeIngredient `json:"recipe_ingredients"`
}

// ShoppingSwapItem is what a ready protein swap puts in place of one recipe ingredient.
type ShoppingSwapItem struct {
	Item   string   `json:"item"`
	Amount *float64 `json:"amount"`
	Unit   *string  `json:"unit"`
}

// ShoppingSwaps is recipe id → diet → recipe ingredient id → its replacement. Ready swaps only.
type ShoppingSwaps map[string]map[Diet]map[string]ShoppingSwapItem

// ShoppingIngredient is the canonical ingredient an item spelling maps to (G1).
type ShoppingIngredient struct {
	ID               string
	Name             string
	Category         string
	IsOnShoppingList bool
}

type ShoppingListInput struct {
	Slots         []ShoppingSlot
	IncludeSnacks bool
	SnacksOnList  bool
	Participants  []ShoppingParticipant
	Recipes       map[string]ShoppingRecipe
	Swaps         ShoppingSwaps
	// Item spelled exactly as written → its ingredient.
	Aliases map[string]ShoppingIngredient
}

// GeneratedShoppingItem is a line as a build makes it: the generated columns of shopping_items.
type GeneratedShoppingItem struct {
	Key          string   `json:"key"`
	IngredientID *string  `json:"ingredient_id"`
	Name         string   `json:"name"`
	Category     string   `json:"category"`
	Amount       *float64 `json:"amount"`
	Unit         *string  `json:"unit"`
	IsExtra      bool     `json:"is_extra"`
	SwappedFor   []string `json:"swapped_for"`
}

type ShoppingListBuild struct {
	Items []GeneratedShoppingItem
	// Recipe and diet pairs that needed a protein swap that is not ready, so that share follows the original recipe.
	MissingSwapCount int
}

type lineTotal struct {
	identityKey  string
	ingredientID *string
	name         string
	category     string
	unit         *string
	amount       float64
	swappedFor   map[string]bool
}

type participantIngredient struct {
	item      string
	amount    *float64
	unit      *string
	isSwapped bool
}

// BuildShoppingList builds a plan's shopping list (G2); see shared/utils/shoppingList.ts for the rules. Amounts are
// one person's portion over portion_days, so each slot takes 1 / portion_days of the recipe per participant; each
// participant's share follows their diet's protein swap; items merge by canonical ingredient and base unit.
func BuildShoppingList(input ShoppingListInput) ShoppingListBuild {
	listedMealTypes := VisibleMealTypes(input.IncludeSnacks && input.SnacksOnList)

	var participants []ShoppingParticipant
	seen := make(map[string]int)
	for _, participant := range input.Participants {
		if index, isSeen := seen[participant.UserID]; isSeen {
			participants[index] = participant
			continue
		}
		seen[participant.UserID] = len(participants)
		participants = append(participants, participant)
	}
	if len(participants) == 0 {
		return ShoppingListBuild{Items: []GeneratedShoppingItem{}}
	}

	var amountLines, extraLines orderedLines
	missingSwaps := make(map[string]bool)

	for _, slot := range input.Slots {
		if slot.RecipeID == nil || !slices.Contains(listedMealTypes, slot.MealType) {
			continue
		}
		recipe, ok := input.Recipes[*slot.RecipeID]
		if !ok {
			continue
		}

		portionShare := 1 / float64(max(recipe.PortionDays, 1))
		for _, participant := range participants {
			ingredients, isSwapMissing := participantIngredients(recipe, participant.Diet, input.Swaps)
			if isSwapMissing {
				missingSwaps[recipe.ID+"|"+string(participant.Diet)] = true
			}

			for _, ingredient := range ingredients {
				mapped, isMapped := input.Aliases[ingredient.item]
				if isMapped && !mapped.IsOnShoppingList {
					continue
				}

				line := lineIdentity(ingredient.item, mapped, isMapped)
				swappedFor := ""
				if ingredient.isSwapped {
					swappedFor = participant.UserID
				}
				if ingredient.amount == nil || ingredient.unit == nil {
					extraLines.add(line.identityKey+"|", line, nil, 0, swappedFor)
					continue
				}

				amount, unit := ToBaseQuantity(*ingredient.amount, *ingredient.unit)
				amountLines.add(line.identityKey+"|"+unit, line, &unit, amount*portionShare, swappedFor)
			}
		}
	}

	identitiesWithAmount := make(map[string]bool)
	for _, key := range amountLines.keys {
		identitiesWithAmount[amountLines.lines[key].identityKey] = true
	}

	items := make([]GeneratedShoppingItem, 0, len(amountLines.keys)+len(extraLines.keys))
	for _, key := range amountLines.keys {
		items = append(items, toGeneratedItem(key, amountLines.lines[key], false))
	}
	for _, key := range extraLines.keys {
		if line := extraLines.lines[key]; !identitiesWithAmount[line.identityKey] {
			items = append(items, toGeneratedItem(key, line, true))
		}
	}

	collator := collate.New(language.Lithuanian)
	slices.SortStableFunc(items, func(first, second GeneratedShoppingItem) int {
		if byCategory := slices.Index(IngredientCategories, first.Category) - slices.Index(IngredientCategories, second.Category); byCategory != 0 {
			return byCategory
		}
		if byName := collator.CompareString(first.Name, second.Name); byName != 0 {
			return byName
		}

		return collator.CompareString(first.Key, second.Key)
	})

	return ShoppingListBuild{Items: items, MissingSwapCount: len(missingSwaps)}
}

// ToBaseQuantity is the amount in its base unit (g, ml), or as written for a unit that is counted on its own.
func ToBaseQuantity(amount float64, unit string) (float64, string) {
	normalised := NormaliseUnit(unit)
	for _, conversion := range unitConversions {
		if conversion.unit == normalised {
			return roundTo(amount*conversion.factor, baseFractionDigits), conversion.baseUnit
		}
	}

	return amount, normalised
}

func NormaliseUnit(unit string) string {
	tidied := strings.ToLower(strings.TrimSpace(unit))
	if spelling, ok := unitSpellings[tidied]; ok {
		return spelling
	}

	return tidied
}

// orderedLines keeps lines in the order they were first added, as a JavaScript Map does.
type orderedLines struct {
	keys  []string
	lines map[string]*lineTotal
}

func (o *orderedLines) add(key string, identity lineTotal, unit *string, amount float64, swappedFor string) {
	if o.lines == nil {
		o.lines = make(map[string]*lineTotal)
	}
	line, ok := o.lines[key]
	if !ok {
		line = &identity
		line.unit = unit
		line.swappedFor = make(map[string]bool)
		o.lines[key] = line
		o.keys = append(o.keys, key)
	}
	line.amount += amount
	if swappedFor != "" {
		line.swappedFor[swappedFor] = true
	}
}

// participantIngredients is the recipe as this diet eats it: as written when the diet allows it, otherwise with its
// ready swap's replacements.
func participantIngredients(recipe ShoppingRecipe, diet Diet, swaps ShoppingSwaps) ([]participantIngredient, bool) {
	asWritten := make([]participantIngredient, 0, len(recipe.Ingredients))
	for _, ingredient := range recipe.Ingredients {
		asWritten = append(asWritten, participantIngredient{item: ingredient.Item, amount: ingredient.Amount, unit: ingredient.Unit})
	}
	if IsRecipeCompatible(diet, recipe.MainProteins) {
		return asWritten, false
	}

	replacements, ok := swaps[recipe.ID][diet]
	if !ok {
		return asWritten, true
	}

	ingredients := make([]participantIngredient, 0, len(recipe.Ingredients))
	for index, ingredient := range recipe.Ingredients {
		if replacement, isReplaced := replacements[ingredient.ID]; isReplaced {
			ingredients = append(ingredients, participantIngredient{item: replacement.Item, amount: replacement.Amount, unit: replacement.Unit, isSwapped: true})
		} else {
			ingredients = append(ingredients, asWritten[index])
		}
	}

	return ingredients, false
}

func lineIdentity(item string, mapped ShoppingIngredient, isMapped bool) lineTotal {
	if !isMapped {
		return lineTotal{identityKey: "item:" + item, name: strings.TrimSpace(item), category: unmappedCategory}
	}

	return lineTotal{identityKey: "ingredient:" + mapped.ID, ingredientID: &mapped.ID, name: mapped.Name, category: mapped.Category}
}

func toGeneratedItem(key string, line *lineTotal, isExtra bool) GeneratedShoppingItem {
	item := GeneratedShoppingItem{
		Key:          key,
		IngredientID: line.ingredientID,
		Name:         line.name,
		Category:     line.category,
		IsExtra:      isExtra,
		SwappedFor:   slices.Sorted(maps.Keys(line.swappedFor)),
	}
	if item.SwappedFor == nil {
		item.SwappedFor = []string{}
	}
	if !isExtra {
		amount := max(roundTo(line.amount, amountFractionDigits), smallestAmount)
		item.Amount = &amount
		item.Unit = line.unit
	}

	return item
}

// roundTo rounds half up, as JavaScript's Math.round does.
func roundTo(value float64, fractionDigits int) float64 {
	scale := math.Pow(10, float64(fractionDigits))

	return math.Floor(value*scale+0.5) / scale
}
