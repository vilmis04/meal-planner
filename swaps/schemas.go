package swaps

import "app/planning"

// The answers' shapes for the AI's structured output (the OpenAPI subset Gemini's responseSchema takes), as
// shared/utils/proteinSwap.schema.ts had them.

func proteinNames() []string {
	names := make([]string, 0, len(planning.Proteins))
	for _, protein := range planning.Proteins {
		names = append(names, string(protein))
	}

	return names
}

func nullableNumber() map[string]any {
	return map[string]any{"type": "NUMBER", "nullable": true}
}

var swapResponseJSONSchema = map[string]any{
	"type": "OBJECT",
	"properties": map[string]any{
		"swaps": map[string]any{
			"type": "ARRAY",
			"items": map[string]any{
				"type": "OBJECT",
				"properties": map[string]any{
					"position":            map[string]any{"type": "INTEGER"},
					"original_protein":    map[string]any{"type": "STRING", "enum": proteinNames()},
					"item":                map[string]any{"type": "STRING"},
					"amount":              nullableNumber(),
					"unit":                map[string]any{"type": "STRING", "nullable": true},
					"replacement_protein": map[string]any{"type": "STRING", "enum": proteinNames()},
				},
				"required": []string{"position", "original_protein", "item", "amount", "unit", "replacement_protein"},
			},
		},
		"note": map[string]any{"type": "STRING", "nullable": true},
		"nutrition": map[string]any{
			"type":     "OBJECT",
			"nullable": true,
			"properties": map[string]any{
				"calories_kcal": nullableNumber(),
				"carbohydrates": nullableNumber(),
				"protein":       nullableNumber(),
				"fat":           nullableNumber(),
			},
			"required": []string{"calories_kcal", "carbohydrates", "protein", "fat"},
		},
	},
	"required": []string{"swaps", "note", "nutrition"},
}

var translationResponseJSONSchema = map[string]any{
	"type": "OBJECT",
	"properties": map[string]any{
		"items": map[string]any{
			"type": "ARRAY",
			"items": map[string]any{
				"type": "OBJECT",
				"properties": map[string]any{
					"position": map[string]any{"type": "INTEGER"},
					"item":     map[string]any{"type": "STRING"},
				},
				"required": []string{"position", "item"},
			},
		},
		"note": map[string]any{"type": "STRING", "nullable": true},
	},
	"required": []string{"items", "note"},
}
