package swaps

import (
	"fmt"
	"slices"
	"strings"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"app/planning"
)

const (
	notTranslatedInReport = "**not translated**"
	toTasteInReport       = "pagal skonį"
)

// PairOutcome is how one recipe and diet went in a run of swaps:generate: its swap (read back with every language)
// and how each translation went.
type PairOutcome struct {
	RecipeName         string
	RecipeCaloriesKcal *float64
	Diet               planning.Diet
	Generate           GenerateResult
	Translations       []LocaleOutcome
	View               *View
}

type LocaleOutcome struct {
	Locale string
	Result TranslateResult
}

// IsFullyTranslated reports whether the pair's swap is stored in every translation language.
func (p PairOutcome) IsFullyTranslated() bool {
	return !slices.ContainsFunc(p.Translations, func(outcome LocaleOutcome) bool {
		return outcome.Result.Status != TranslateTranslated && outcome.Result.Status != TranslatePresent
	})
}

// BuildReport is the review report of a run (swap-review.md): every pair's swap next to the lines it replaces, in
// every language, sorted by recipe name as Lithuanian sorts it.
func BuildReport(outcomes []PairOutcome) string {
	sorted := slices.Clone(outcomes)
	collator := collate.New(language.Lithuanian)
	slices.SortStableFunc(sorted, func(a, b PairOutcome) int {
		if order := collator.CompareString(a.RecipeName, b.RecipeName); order != 0 {
			return order
		}

		return strings.Compare(string(a.Diet), string(b.Diet))
	})

	missingCount, untranslatedCount := 0, 0
	for _, outcome := range sorted {
		if outcome.Generate.Status != GenerateReady {
			missingCount++
		}
		if !outcome.IsFullyTranslated() {
			untranslatedCount++
		}
	}

	sections := []string{
		"# Protein swap review",
		"",
		fmt.Sprintf("%d pairs, %d with a swap, %d without; %d with a swap not translated into every language.",
			len(sorted), len(sorted)-missingCount, missingCount, untranslatedCount),
		"",
	}
	for _, outcome := range sorted {
		sections = append(sections, reportSection(outcome))
	}

	return strings.Join(sections, "\n")
}

func reportSection(outcome PairOutcome) string {
	title := fmt.Sprintf("### %s (%s)", outcome.RecipeName, outcome.Diet)
	if outcome.Generate.Status != GenerateReady || outcome.View == nil {
		detail := ""
		if outcome.Generate.Status == GenerateUnavailable {
			detail = ", retry after " + outcome.Generate.RetryAfter.UTC().Format(javaScriptISOLayout)
		}

		return fmt.Sprintf("%s\n\n**No swap: %s%s**\n", title, outcome.Generate.Status, detail)
	}

	swap := outcome.View
	languages := make([]string, 0, len(TranslationLocales))
	separators := make([]string, 0, len(TranslationLocales))
	for _, locale := range TranslationLocales {
		languages = append(languages, strings.ToUpper(locale))
		separators = append(separators, "---")
	}
	lines := []string{
		title,
		"",
		fmt.Sprintf("| # | Original | Swap | %s | Protein |", strings.Join(languages, " | ")),
		fmt.Sprintf("| --- | --- | --- | %s | --- |", strings.Join(separators, " | ")),
	}
	for _, item := range swap.Items {
		row := fmt.Sprintf("| %d | %s, %s | %s, %s | ", item.Position,
			item.Original.Item, formatReportAmount(item.Original.Amount, item.Original.Unit),
			item.Item, formatReportAmount(item.Amount, item.Unit))
		for _, locale := range TranslationLocales {
			row += translatedItem(item, locale) + " | "
		}
		lines = append(lines, row+string(item.ReplacementProtein)+" |")
	}

	lines = append(lines, "", "- Note: "+stringOr(swap.Note, "none"))
	for _, locale := range TranslationLocales {
		lines = append(lines, translatedNoteLine(outcome, locale))
	}

	kcal := "dropped (implausible or missing)"
	if swap.Nutrition != nil {
		kcal = formatNumber(swap.Nutrition.CaloriesKcal)
	}
	originalKcal := "?"
	if outcome.RecipeCaloriesKcal != nil {
		originalKcal = formatNumber(*outcome.RecipeCaloriesKcal)
	}
	lines = append(lines, fmt.Sprintf("- Nutrition (approximate): %s kcal -> %s kcal", originalKcal, kcal), "")

	return strings.Join(lines, "\n")
}

func translatedNoteLine(outcome PairOutcome, locale string) string {
	text := notTranslatedInReport
	index := slices.IndexFunc(outcome.View.Notes, func(note NoteText) bool { return note.Locale == locale })
	if index >= 0 {
		text = stringOr(outcome.View.Notes[index].Note, "none")
	}
	failure := ""
	outcomeIndex := slices.IndexFunc(outcome.Translations, func(translated LocaleOutcome) bool { return translated.Locale == locale })
	if outcomeIndex >= 0 && outcome.Translations[outcomeIndex].Result.Status == TranslateFailed {
		failure = fmt.Sprintf(" (%s)", outcome.Translations[outcomeIndex].Result.Error)
	}

	return fmt.Sprintf("- Note (%s): %s%s", strings.ToUpper(locale), text, failure)
}

func translatedItem(item ViewItem, locale string) string {
	index := slices.IndexFunc(item.Texts, func(text ItemText) bool { return text.Locale == locale })
	if index < 0 {
		return notTranslatedInReport
	}

	return item.Texts[index].Item
}

func formatReportAmount(amount *float64, unit *string) string {
	if amount == nil {
		return toTasteInReport
	}

	return formatNumber(*amount) + " " + stringOr(unit, "")
}
