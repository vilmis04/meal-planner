// Package adjustment interprets a plan adjustment request with the AI. The plan's days and meal types and the
// ingredient names give the context; the answer is validated (planning.ValidatePlanAdjustment) and cached by the hash
// of the model and the prompt, so the same request on the same days reaches the AI once. Nothing is applied here: the
// user confirms the constraints, and POST /api/plans/{id}/generate applies them with the rule-based generator.
package adjustment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"app/ai"
	"app/dataapi"
	"app/planning"
)

type Status string

const (
	StatusInterpreted Status = "interpreted"
	StatusNotFound    Status = "not-found"
	StatusLimited     Status = "limited"
	StatusUnavailable Status = "unavailable"
)

// aiCallsPerHour caps interpretations that call the AI (cache misses), per user.
const aiCallsPerHour = 20

type Result struct {
	Status     Status                   `json:"status"`
	Adjustment *planning.PlanAdjustment `json:"adjustment,omitempty"`
}

var limiter = NewHourlyLimiter(aiCallsPerHour, time.Now)

// Interpret turns the request text, already normalised, into constraints for the user to confirm.
func Interpret(ctx context.Context, client ai.Client, userID, planID, text string) (Result, error) {
	plan, err := dataapi.Read[*struct {
		ID            string `json:"id"`
		StartDate     string `json:"start_date"`
		DayCount      int    `json:"day_count"`
		IncludeSnacks bool   `json:"include_snacks"`
	}](ctx, userID, dataapi.Query{
		Table: "meal_plans", Select: "id, start_date, day_count, include_snacks", Single: "maybe",
		Filters: []dataapi.Filter{{Column: "id", Operator: "eq", Value: jsonValue(planID)}},
	})
	if err != nil {
		return Result{}, fmt.Errorf("loading plan %s: %w", planID, err)
	}
	if plan == nil {
		return Result{Status: StatusNotFound}, nil
	}
	if !planning.IsISODate(plan.StartDate) || plan.DayCount < planning.PlanDayCountMin || plan.DayCount > planning.PlanDayCountMax {
		return Result{}, fmt.Errorf("plan %s has an invalid start date or day count", planID)
	}

	ingredients, err := dataapi.Read[[]planning.AdjustmentIngredient](ctx, userID, dataapi.Query{
		Table: "ingredients", Select: "id, name", Order: []dataapi.Order{{Column: "name", Ascending: true}},
	})
	if err != nil {
		return Result{}, fmt.Errorf("loading ingredients: %w", err)
	}
	adjustmentContext := planning.AdjustmentContext{
		StartDate: plan.StartDate, DayCount: plan.DayCount, MealTypes: planning.VisibleMealTypes(plan.IncludeSnacks), Ingredients: ingredients,
	}

	promptHash := hashPrompt(client.Model(), planning.BuildPlanAdjustmentPrompt(adjustmentContext, text, nil))
	// The request text is never logged: it is the user's own words.
	logger := slog.With("event", "plan_adjustment.interpret", "planId", planID, "model", client.Model())

	if cached := loadInterpretation(ctx, promptHash); cached != nil {
		logger.InfoContext(ctx, "plan adjustment interpreted", "outcome", "cached")
		return Result{Status: StatusInterpreted, Adjustment: cached}, nil
	}
	if !limiter.Allow(userID) {
		logger.InfoContext(ctx, "plan adjustment limited", "outcome", "limited")
		return Result{Status: StatusLimited}, nil
	}

	started := time.Now()
	result := ai.GenerateValidated(ctx, client, ai.ValidatedRequest[planning.PlanAdjustment]{
		BuildPrompt: func(previousErrors []string) string {
			return planning.BuildPlanAdjustmentPrompt(adjustmentContext, text, previousErrors)
		},
		Schema: planning.PlanAdjustmentResponseSchema(),
		Validate: func(raw json.RawMessage) (planning.PlanAdjustment, []string) {
			return planning.ValidatePlanAdjustment(adjustmentContext, raw)
		},
		OnAttemptFailed: func(attempt int, message string) {
			logger.WarnContext(ctx, "plan adjustment attempt failed", "outcome", "attempt_failed", "attempt", attempt, "error", message)
		},
	})
	if result.Err != nil {
		logger.ErrorContext(ctx, "plan adjustment failed", "outcome", "failed", "attempts", result.Attempts,
			"error", result.Err.Error(), "ms", time.Since(started).Milliseconds())
		return Result{Status: StatusUnavailable}, nil
	}

	// The cache only saves AI calls: a failed write still gives the user their answer.
	if err := saveInterpretation(ctx, promptHash, client.Model(), result.Value); err != nil {
		logger.ErrorContext(ctx, "caching the plan adjustment failed", "outcome", "cache_failed", "error", err.Error())
	}
	constraints := result.Value.Constraints
	logger.InfoContext(ctx, "plan adjustment interpreted", "outcome", "interpreted", "attempts", result.Attempts,
		"ms", time.Since(started).Milliseconds(),
		"excludedProteinCount", len(constraints.ExcludedProteins), "excludedIngredientCount", len(constraints.ExcludedIngredients),
		"quickMealCount", len(constraints.QuickMeals), "unsupportedCount", len(result.Value.Unsupported))

	return Result{Status: StatusInterpreted, Adjustment: &result.Value}, nil
}

// HourlyLimiter caps calls per user over the last hour. In memory, per process: enough for one container.
type HourlyLimiter struct {
	limit int
	now   func() time.Time
	mutex sync.Mutex
	calls map[string][]time.Time
}

func NewHourlyLimiter(limit int, now func() time.Time) *HourlyLimiter {
	return &HourlyLimiter{limit: limit, now: now, calls: make(map[string][]time.Time)}
}

// Allow records a call and reports whether the user is still under the limit.
func (l *HourlyLimiter) Allow(userID string) bool {
	l.mutex.Lock()
	defer l.mutex.Unlock()

	since := l.now().Add(-time.Hour)
	var recent []time.Time
	for _, call := range l.calls[userID] {
		if call.After(since) {
			recent = append(recent, call)
		}
	}
	if len(recent) >= l.limit {
		l.calls[userID] = recent
		return false
	}
	l.calls[userID] = append(recent, l.now())

	return true
}

// loadInterpretation reads a cached answer as the service role, the only role that can reach the cache. An
// unreadable or invalid entry counts as a miss.
func loadInterpretation(ctx context.Context, promptHash string) *planning.PlanAdjustment {
	row, err := dataapi.Read[*struct {
		Adjustment planning.PlanAdjustment `json:"adjustment"`
	}](ctx, "", dataapi.Query{
		Table: "plan_adjustment_interpretations", Select: "adjustment", Single: "maybe",
		Filters: []dataapi.Filter{{Column: "prompt_hash", Operator: "eq", Value: jsonValue(promptHash)}},
	})
	if err != nil || row == nil || planning.ValidateConstraints(row.Adjustment.Constraints) != nil {
		return nil
	}

	return &row.Adjustment
}

func saveInterpretation(ctx context.Context, promptHash, model string, adjustment planning.PlanAdjustment) error {
	values, err := json.Marshal(map[string]any{"prompt_hash": promptHash, "model": model, "adjustment": adjustment})
	if err != nil {
		return err
	}
	result := dataapi.AsService(ctx, func(ctx context.Context) dataapi.Result {
		return dataapi.Run(ctx, dataapi.Query{Table: "plan_adjustment_interpretations", Method: "upsert", OnConflict: "prompt_hash", Values: values})
	})
	if result.Error != nil {
		return fmt.Errorf("%s (%s)", result.Error.Message, result.Error.Code)
	}

	return nil
}

// hashPrompt is the cache key: the prompt holds the request and all of its context, so a change to either is a new
// key. It is the key the Nuxt server used, so its cached answers stay valid.
func hashPrompt(model, prompt string) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%d\n%s\n%s", planning.PlanAdjustmentPromptVersion, model, prompt))

	return hex.EncodeToString(sum[:])
}

func jsonValue(value any) json.RawMessage {
	encoded, _ := json.Marshal(value)

	return encoded
}
