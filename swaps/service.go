package swaps

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"time"

	"app/ai"
	"app/planning"
)

// The swap generator: Generate makes a missing or stale swap in DefaultLocale, and Translate translates a ready one
// into another language, each once; stored ones are read, not asked for again. A port of
// the Nuxt server's proteinSwapService.ts. Its cache rule:
//
//	stored, ready and made from the current ingredients  -> return it, no AI call
//	another run is generating it                         -> "pending"
//	failed recently                                      -> "unavailable" until retry_after
//	otherwise                                            -> claim it (one winner), ask the AI, save, return

type GenerateStatus string

const (
	GenerateReady       GenerateStatus = "ready"
	GeneratePending     GenerateStatus = "pending"
	GenerateUnavailable GenerateStatus = "unavailable"
	GenerateNotNeeded   GenerateStatus = "not-needed"
	GenerateNotFound    GenerateStatus = "not-found"
)

// GenerateResult is how getting a pair's swap went.
type GenerateResult struct {
	Status GenerateStatus
	// Generated is true when this run asked the AI for the swap, false when it was stored already.
	Generated  bool
	RetryAfter time.Time
}

type TranslateStatus string

const (
	TranslateTranslated TranslateStatus = "translated"
	TranslatePresent    TranslateStatus = "present"
	// TranslateNoSwap: the pair has no ready swap from the current ingredients to translate (generate it first).
	TranslateNoSwap TranslateStatus = "no-swap"
	TranslateFailed TranslateStatus = "failed"
)

type TranslateResult struct {
	Status TranslateStatus
	Error  string
}

// Service generates and translates swaps.
type Service struct {
	Store Store
	// AI is the client to ask; the swaps:generate command checks it has a key before it runs.
	AI  ai.Client
	Now func() time.Time
}

// Generate returns the stored swap of a pair, or generates it.
func (s *Service) Generate(ctx context.Context, recipeID string, diet planning.Diet) (GenerateResult, error) {
	key := Key{RecipeID: recipeID, Diet: diet}
	recipe, err := s.Store.LoadRecipe(ctx, recipeID)
	if err != nil {
		return GenerateResult{}, err
	}
	if recipe == nil {
		return GenerateResult{Status: GenerateNotFound}, nil
	}
	if planning.IsRecipeCompatible(diet, recipe.MainProteins) {
		return GenerateResult{Status: GenerateNotNeeded}, nil
	}

	sourceHash := SourceHash(recipe.Recipe)
	stored, err := s.Store.LoadSwap(ctx, key)
	if err != nil {
		return GenerateResult{}, err
	}
	switch decideFromCache(stored.state(), sourceHash, s.now()) {
	case cacheHit:
		return GenerateResult{Status: GenerateReady}, nil
	case cacheWait:
		return GenerateResult{Status: GeneratePending}, nil
	case cacheUnavailable:
		return GenerateResult{Status: GenerateUnavailable, RetryAfter: *stored.RetryAfter}, nil
	}

	claimed, err := s.Store.Claim(ctx, key, sourceHash)
	if err != nil {
		return GenerateResult{}, err
	}
	if !claimed {
		return s.afterLostClaim(ctx, key, sourceHash)
	}

	failures := 1
	if stored != nil {
		failures = stored.Attempts + 1
	}

	started := time.Now()
	logFields := []any{"recipeId", recipeID, "diet", diet, "locale", DefaultLocale, "model", s.AI.Model()}
	result := ai.GenerateValidated(ctx, s.AI, ai.ValidatedRequest[ValidatedSwap]{
		BuildPrompt: func(previousErrors []string) string { return BuildPrompt(*recipe, diet, previousErrors) },
		Schema:      swapResponseJSONSchema,
		Validate: func(raw json.RawMessage) (ValidatedSwap, []string) {
			return ValidateSwap(*recipe, diet, raw)
		},
		OnAttemptFailed: func(attempt int, message string) {
			slog.WarnContext(ctx, "protein_swap.generate", append(logFields, "outcome", "attempt_failed", "attempt", attempt, "error", message)...)
		},
	})
	if result.Err != nil {
		retryAfter := nextRetryAfter(failures, s.now())
		if err := s.Store.MarkFailed(ctx, key, failures, result.Err.Error(), retryAfter); err != nil {
			return GenerateResult{}, err
		}
		slog.ErrorContext(ctx, "protein_swap.generate", append(logFields, "outcome", "failed", "failures", failures,
			"attempts", result.Attempts, "error", result.Err.Error(), "retryAfter", retryAfter, "ms", time.Since(started).Milliseconds())...)

		return GenerateResult{Status: GenerateUnavailable, RetryAfter: retryAfter}, nil
	}

	if err := s.Store.Save(ctx, key, result.Value, sourceHash, s.AI.Model()); err != nil {
		return GenerateResult{}, err
	}
	slog.InfoContext(ctx, "protein_swap.generate", append(logFields, "outcome", "ready", "attempts", result.Attempts,
		"items", len(result.Value.Items), "ms", time.Since(started).Milliseconds())...)

	return GenerateResult{Status: GenerateReady, Generated: true}, nil
}

// Translate translates the stored, ready swap of a pair into one language, once: a swap already translated into it is
// left alone. A failure is logged and stored nowhere, so the next run tries again (the swap shows in Lithuanian till
// then).
func (s *Service) Translate(ctx context.Context, recipeID string, diet planning.Diet, locale string) (TranslateResult, error) {
	key := Key{RecipeID: recipeID, Diet: diet}
	recipe, err := s.Store.LoadRecipe(ctx, recipeID)
	if err != nil || recipe == nil {
		return TranslateResult{Status: TranslateNoSwap}, err
	}
	stored, err := s.Store.LoadSwap(ctx, key)
	if err != nil {
		return TranslateResult{}, err
	}
	if !isFresh(storedSwapOf(stored), SourceHash(recipe.Recipe)) {
		return TranslateResult{Status: TranslateNoSwap}, nil
	}
	if slices.ContainsFunc(stored.Translations, func(note NoteText) bool { return note.Locale == locale }) {
		return TranslateResult{Status: TranslatePresent}, nil
	}

	lines, err := s.Store.LoadRecipeLineTranslations(ctx, recipeID, locale)
	if err != nil {
		return TranslateResult{}, err
	}
	source := TranslationSource{RecipeName: recipe.Name, Diet: diet, Note: stored.Note}
	for _, item := range stored.Items {
		index := slices.IndexFunc(recipe.Ingredients, func(ingredient Ingredient) bool { return ingredient.ID == item.RecipeIngredientID })
		if index < 0 {
			continue
		}
		original := recipe.Ingredients[index]
		var originalTranslated *string
		if line, isTranslated := lines[item.RecipeIngredientID]; isTranslated {
			originalTranslated = &line
		}
		source.Items = append(source.Items, TranslationSourceItem{
			RecipeIngredientID: item.RecipeIngredientID,
			Position:           original.Position,
			Original:           original.Item,
			OriginalTranslated: originalTranslated,
			Item:               item.Item,
			ReplacementProtein: item.ReplacementProtein,
		})
	}

	started := time.Now()
	logFields := []any{"recipeId", recipeID, "diet", diet, "locale", DefaultLocale, "to", locale, "model", s.AI.Model()}
	result := ai.GenerateValidated(ctx, s.AI, ai.ValidatedRequest[Translation]{
		BuildPrompt: func(previousErrors []string) string { return BuildTranslationPrompt(source, locale, previousErrors) },
		Schema:      translationResponseJSONSchema,
		Validate: func(raw json.RawMessage) (Translation, []string) {
			return ValidateTranslation(source, locale, raw)
		},
		OnAttemptFailed: func(attempt int, message string) {
			slog.WarnContext(ctx, "protein_swap.translate", append(logFields, "outcome", "attempt_failed", "attempt", attempt, "error", message)...)
		},
	})
	if result.Err != nil {
		slog.ErrorContext(ctx, "protein_swap.translate", append(logFields, "outcome", "failed", "attempts", result.Attempts,
			"error", result.Err.Error(), "ms", time.Since(started).Milliseconds())...)

		return TranslateResult{Status: TranslateFailed, Error: result.Err.Error()}, nil
	}

	if err := s.Store.SaveTranslation(ctx, key, result.Value); err != nil {
		return TranslateResult{}, err
	}
	slog.InfoContext(ctx, "protein_swap.translate", append(logFields, "outcome", "translated", "attempts", result.Attempts,
		"ms", time.Since(started).Milliseconds())...)

	return TranslateResult{Status: TranslateTranslated}, nil
}

// afterLostClaim answers a pair another run claimed first: it is generating it, or has just finished.
func (s *Service) afterLostClaim(ctx context.Context, key Key, sourceHash string) (GenerateResult, error) {
	latest, err := s.Store.LoadSwap(ctx, key)
	if err != nil {
		return GenerateResult{}, err
	}
	if isFresh(storedSwapOf(latest), sourceHash) {
		return GenerateResult{Status: GenerateReady}, nil
	}
	if latest != nil && latest.Status == "failed" && latest.RetryAfter != nil {
		return GenerateResult{Status: GenerateUnavailable, RetryAfter: *latest.RetryAfter}, nil
	}

	return GenerateResult{Status: GeneratePending}, nil
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}

	return time.Now()
}

func storedSwapOf(stored *StoredSwap) *storedSwap {
	if stored == nil {
		return nil
	}

	return &stored.storedSwap
}
