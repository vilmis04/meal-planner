package swaps

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"app/ai"
	"app/planning"
)

// memoryStore keeps swaps the way the database does, for the service's logic.
type memoryStore struct {
	mutex        sync.Mutex
	recipes      map[string]GenerationRecipe
	lines        map[string]map[string]string
	swaps        map[Key]*StoredSwap
	now          func() time.Time
	refuseClaims bool
}

func newMemoryStore(now func() time.Time, recipes ...GenerationRecipe) *memoryStore {
	store := &memoryStore{recipes: map[string]GenerationRecipe{}, lines: map[string]map[string]string{}, swaps: map[Key]*StoredSwap{}, now: now}
	for _, recipe := range recipes {
		store.recipes[recipe.ID] = recipe
	}

	return store
}

func (m *memoryStore) LoadRecipe(_ context.Context, recipeID string) (*GenerationRecipe, error) {
	recipe, isStored := m.recipes[recipeID]
	if !isStored {
		return nil, nil
	}

	return &recipe, nil
}

func (m *memoryStore) LoadRecipeLineTranslations(_ context.Context, recipeID, _ string) (map[string]string, error) {
	return m.lines[recipeID], nil
}

func (m *memoryStore) LoadSwap(_ context.Context, key Key) (*StoredSwap, error) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	stored, isStored := m.swaps[key]
	if !isStored {
		return nil, nil
	}
	copied := *stored

	return &copied, nil
}

// Claim follows claim_recipe_protein_swap().
func (m *memoryStore) Claim(_ context.Context, key Key, sourceHash string) (bool, error) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	if m.refuseClaims {
		return false, nil
	}
	stored, isStored := m.swaps[key]
	now := m.now()
	if isStored && decideFromCache(stored.state(), sourceHash, now) != cacheGenerate {
		return false, nil
	}
	if !isStored {
		stored = &StoredSwap{}
		m.swaps[key] = stored
	}
	stored.Status, stored.ClaimedAt = "pending", &now

	return true, nil
}

func (m *memoryStore) Save(_ context.Context, key Key, swap ValidatedSwap, sourceHash, _ string) error {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	stored := m.swaps[key]
	stored.Status, stored.SourceHash, stored.PromptVersion, stored.Note, stored.ClaimedAt = "ready", &sourceHash, pointer(PromptVersion), swap.Note, nil
	stored.Translations = []NoteText{{Locale: DefaultLocale, Note: swap.Note}}
	stored.Items = nil
	for _, item := range swap.Items {
		stored.Items = append(stored.Items, storedItem{
			RecipeIngredientID: item.RecipeIngredientID, Item: item.Item, Amount: item.Amount, Unit: item.Unit,
			ReplacementProtein: item.ReplacementProtein, Texts: []ItemText{{Locale: DefaultLocale, Item: item.Item}},
		})
	}

	return nil
}

func (m *memoryStore) SaveTranslation(_ context.Context, key Key, translation Translation) error {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	stored := m.swaps[key]
	stored.Translations = append(stored.Translations, NoteText{Locale: translation.Locale, Note: translation.Note})

	return nil
}

func (m *memoryStore) MarkFailed(_ context.Context, key Key, attempts int, _ string, retryAfter time.Time) error {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	stored := m.swaps[key]
	stored.Status, stored.Attempts, stored.RetryAfter, stored.ClaimedAt = "failed", attempts, &retryAfter, nil

	return nil
}

// fakeAI answers each prompt with the next answer, and remembers the prompts.
type fakeAI struct {
	answers []any
	prompts []string
}

func (f *fakeAI) Model() string { return "fake-model" }

func (f *fakeAI) GenerateJSON(_ context.Context, prompt string, _ any) (json.RawMessage, error) {
	f.prompts = append(f.prompts, prompt)
	if len(f.answers) == 0 {
		return nil, &ai.Error{Message: "no answer left", IsRetryable: false}
	}
	answer := f.answers[0]
	f.answers = f.answers[1:]
	if err, isError := answer.(error); isError {
		return nil, err
	}

	return json.Marshal(answer)
}

var soyChunksAnswer = map[string]any{
	"swaps": []map[string]any{soyChunks}, "note": "Sojų gabaliukus išmirkyti 10 min.",
	"nutrition": map[string]any{"calories_kcal": 430, "carbohydrates": 42, "protein": 30, "fat": 11},
}

func newTestService(answers ...any) (*Service, *memoryStore, *fakeAI, *time.Time) {
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	store := newMemoryStore(clock, chickenRecipe("poultry"))
	client := &fakeAI{answers: answers}

	return &Service{Store: store, AI: client, Now: clock}, store, client, &now
}

func TestGenerateAsksOnceAndServesTheStoredSwapAfterThat(t *testing.T) {
	service, _, client, _ := newTestService(soyChunksAnswer)
	ctx := context.Background()

	first, err := service.Generate(ctx, "r1", "vegetarian")
	if err != nil || first.Status != GenerateReady || !first.Generated {
		t.Fatalf("first = %+v (%v)", first, err)
	}
	second, err := service.Generate(ctx, "r1", "vegetarian")
	if err != nil || second.Status != GenerateReady || second.Generated {
		t.Fatalf("second = %+v (%v)", second, err)
	}
	if len(client.prompts) != 1 {
		t.Fatalf("asked the AI %d times", len(client.prompts))
	}

	// Another diet is a pair of its own.
	if fish, _ := service.Generate(ctx, "r1", "fish"); fish.Status != GenerateUnavailable {
		t.Fatalf("fish = %+v, want unavailable (the fake has no answer left)", fish)
	}
}

func TestGenerateNeedsNoAIForAFittingOrUnknownRecipe(t *testing.T) {
	service, _, client, _ := newTestService()
	ctx := context.Background()
	if result, _ := service.Generate(ctx, "r1", "poultry"); result.Status != GenerateNotNeeded {
		t.Fatalf("poultry = %+v", result)
	}
	if result, _ := service.Generate(ctx, "missing", "vegetarian"); result.Status != GenerateNotFound {
		t.Fatalf("unknown recipe = %+v", result)
	}
	if len(client.prompts) != 0 {
		t.Fatal("the AI was asked")
	}
}

func TestGenerateStoresAFailureAndWaitsLongerEachTime(t *testing.T) {
	refused := &ai.Error{Message: "Gemini answered HTTP 400", IsRetryable: false}
	service, store, client, now := newTestService(refused, refused, soyChunksAnswer)
	ctx := context.Background()

	failed, _ := service.Generate(ctx, "r1", "vegetarian")
	if failed.Status != GenerateUnavailable || failed.RetryAfter != now.Add(5*time.Minute) {
		t.Fatalf("first failure = %+v", failed)
	}
	if waiting, _ := service.Generate(ctx, "r1", "vegetarian"); waiting.Status != GenerateUnavailable || len(client.prompts) != 1 {
		t.Fatalf("before the retry time = %+v after %d prompts", waiting, len(client.prompts))
	}

	*now = now.Add(5 * time.Minute)
	again, _ := service.Generate(ctx, "r1", "vegetarian")
	if again.Status != GenerateUnavailable || again.RetryAfter != now.Add(time.Hour) {
		t.Fatalf("second failure = %+v", again)
	}
	if stored, _ := store.LoadSwap(ctx, Key{"r1", "vegetarian"}); stored.Attempts != 2 {
		t.Fatalf("attempts = %d", stored.Attempts)
	}

	*now = now.Add(time.Hour)
	if ready, _ := service.Generate(ctx, "r1", "vegetarian"); ready.Status != GenerateReady {
		t.Fatalf("after the retry time = %+v", ready)
	}
}

func TestGenerateAsksAgainWithTheErrorsOfAnInvalidAnswer(t *testing.T) {
	invalid := map[string]any{"swaps": []map[string]any{change(soyChunks, map[string]any{"position": 9})}, "note": nil, "nutrition": nil}
	service, _, client, _ := newTestService(invalid, soyChunksAnswer)

	if result, _ := service.Generate(context.Background(), "r1", "vegetarian"); result.Status != GenerateReady {
		t.Fatalf("result = %+v", result)
	}
	if len(client.prompts) != 2 || !strings.Contains(client.prompts[1], "position 9: the recipe has no ingredient at this position") {
		t.Fatalf("prompts = %q", client.prompts)
	}
}

func TestGenerateRegeneratesWhenTheIngredientsChangeAndWaitsForAnotherRun(t *testing.T) {
	service, store, client, _ := newTestService(soyChunksAnswer, soyChunksAnswer)
	ctx := context.Background()
	_, _ = service.Generate(ctx, "r1", "vegetarian")

	changed := store.recipes["r1"]
	changed.Ingredients = append(changed.Ingredients, Ingredient{ID: "i9", Position: 9, Item: "Pipirai"})
	store.recipes["r1"] = changed
	if result, _ := service.Generate(ctx, "r1", "vegetarian"); result.Status != GenerateReady || !result.Generated || len(client.prompts) != 2 {
		t.Fatalf("after a change = %+v, %d prompts", result, len(client.prompts))
	}

	// Another run holds a fresh claim.
	key := Key{"r1", "fish"}
	claimedAt := store.now()
	store.swaps[key] = &StoredSwap{storedSwap: storedSwap{Status: "pending"}, ClaimedAt: &claimedAt}
	if result, _ := service.Generate(ctx, "r1", "fish"); result.Status != GeneratePending {
		t.Fatalf("claimed by another run = %+v", result)
	}

	// Lost the race to a run that has just finished.
	store.refuseClaims = true
	store.swaps[key] = &StoredSwap{storedSwap: storedSwap{Status: "rejected"}}
	if result, _ := service.Generate(ctx, "r1", "fish"); result.Status != GeneratePending {
		t.Fatalf("lost claim = %+v", result)
	}
}

func TestTranslateOnceWithTheRecipesOwnLineAsContext(t *testing.T) {
	translated := map[string]any{"items": []map[string]any{{"position": 1, "item": "Soy chunks"}}, "note": "Soak the soy chunks for 10 min."}
	service, store, client, _ := newTestService(soyChunksAnswer, translated)
	store.lines["r1"] = map[string]string{"i1": "Chicken fillet"}
	ctx := context.Background()

	if result, _ := service.Translate(ctx, "r1", "vegetarian", "en"); result.Status != TranslateNoSwap {
		t.Fatalf("before the swap = %+v", result)
	}
	_, _ = service.Generate(ctx, "r1", "vegetarian")
	first, err := service.Translate(ctx, "r1", "vegetarian", "en")
	if err != nil || first.Status != TranslateTranslated {
		t.Fatalf("first = %+v (%v)", first, err)
	}
	if !strings.Contains(client.prompts[1], `"Vištienos filė" (British English: "Chicken fillet") -> "Sojų gabaliukai"`) {
		t.Fatalf("translation prompt:\n%s", client.prompts[1])
	}
	if again, _ := service.Translate(ctx, "r1", "vegetarian", "en"); again.Status != TranslatePresent || len(client.prompts) != 2 {
		t.Fatalf("second = %+v after %d prompts", again, len(client.prompts))
	}
}

func TestATranslationThatFailsIsNotStored(t *testing.T) {
	invalid := map[string]any{"items": []map[string]any{}, "note": nil}
	service, store, _, _ := newTestService(soyChunksAnswer, invalid, invalid, invalid)
	ctx := context.Background()
	_, _ = service.Generate(ctx, "r1", "vegetarian")

	result, err := service.Translate(ctx, "r1", "vegetarian", "en")
	if err != nil || result.Status != TranslateFailed || !strings.Contains(result.Error, "missing positions: 1") {
		t.Fatalf("result = %+v (%v)", result, err)
	}
	if stored, _ := store.LoadSwap(ctx, Key{"r1", planning.Diet("vegetarian")}); len(stored.Translations) != 1 {
		t.Fatalf("translations = %+v", stored.Translations)
	}
}
