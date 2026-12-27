// Package scheduled makes scheduled plans: every enabled schedule whose run day is today, on the schedule's own clock,
// gets the plan for its next period, generated and with its shopping list built, and the people it concerns get a
// notice. The plan is an ordinary draft people change as they like.
//
// Running again is safe: create_scheduled_meal_plan() keeps one plan per schedule and period, and a plan an earlier
// run made, or people made themselves for some of those days, is left as it is (not generated again, and no one is told
// again). A plan someone deleted is not made again. A run day that was missed is not caught
// up later.
//
// Reading the schedules is the one thing every schedule needs, so it failing fails the run. After that each schedule
// stands alone: one that fails is logged, and the others go on.
package scheduled

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"app/dataapi"
	"app/generation"
	"app/planning"
	"app/push"
	"app/services"
	"app/shopping"
)

type Status string

const (
	StatusCreated  Status = "created"
	StatusExisting Status = "existing"
	StatusDisabled Status = "disabled"
	StatusSkipped  Status = "skipped"
	StatusFailed   Status = "failed"
)

const (
	scheduleDisabledMessage = "schedule_disabled"
	// Someone deleted the plan the schedule made for this period.
	periodSkippedMessage = "schedule_period_skipped"
)

// Run is a run's summary, as the cron route answered it.
type Run struct {
	RanAt         string   `json:"ranAt"`
	ScheduleCount int      `json:"scheduleCount"`
	CreatedCount  int      `json:"createdCount"`
	ExistingCount int      `json:"existingCount"`
	DisabledCount int      `json:"disabledCount"`
	SkippedCount  int      `json:"skippedCount"`
	FailedCount   int      `json:"failedCount"`
	Results       []Result `json:"results"`
}

type Result struct {
	ScheduleID  string  `json:"scheduleId"`
	Kind        string  `json:"kind"`
	UserID      *string `json:"userId"`
	HouseholdID *string `json:"householdId"`
	Status      Status  `json:"status"`
	PlanID      *string `json:"planId,omitempty"`
	StartDate   string  `json:"startDate,omitempty"`
	EndDate     string  `json:"endDate,omitempty"`
	// For a created plan: how its generation and shopping list went, and how many people were told.
	Generation    generation.Status `json:"generation,omitempty"`
	ShoppingList  shopping.Status   `json:"shoppingList,omitempty"`
	NotifiedCount *int              `json:"notifiedCount,omitempty"`
	// For a failed schedule: the step it failed at, and why.
	Step    string `json:"step,omitempty"`
	Message string `json:"message,omitempty"`
}

type schedule struct {
	ID            string  `json:"id"`
	Kind          string  `json:"kind"`
	UserID        *string `json:"user_id"`
	HouseholdID   *string `json:"household_id"`
	CreateWeekday int     `json:"create_weekday"`
	StartWeekday  int     `json:"start_weekday"`
	DayCount      int     `json:"day_count"`
	TimeZone      string  `json:"time_zone"`
}

// CreatePlans runs every due schedule, one at a time: the job is not in a hurry, and the database serves people
// meanwhile.
func CreatePlans(ctx context.Context, now time.Time) (Run, error) {
	started := time.Now()
	schedules, err := dataapi.Read[[]schedule](ctx, "", dataapi.Query{
		Table:   "plan_schedules",
		Select:  "id, kind, user_id, household_id, create_weekday, start_weekday, day_count, time_zone",
		Filters: []dataapi.Filter{{Column: "is_enabled", Operator: "eq", Value: json.RawMessage("true")}},
		Order:   []dataapi.Order{{Column: "id", Ascending: true}},
	})
	if err != nil {
		return Run{}, fmt.Errorf("loading the enabled plan schedules: %w", err)
	}

	// One store of each for the run, so the recipe library, swaps and aliases are read once.
	generationStore, shoppingStore := generation.ForService(), shopping.ForService()
	run := Run{RanAt: now.UTC().Format("2006-01-02T15:04:05.000Z"), ScheduleCount: len(schedules), Results: []Result{}}
	for _, due := range schedules {
		result, isDue := runSchedule(ctx, generationStore, shoppingStore, due, now)
		if !isDue {
			continue
		}
		run.Results = append(run.Results, result)
		switch result.Status {
		case StatusCreated:
			run.CreatedCount++
		case StatusExisting:
			run.ExistingCount++
		case StatusDisabled:
			run.DisabledCount++
		case StatusSkipped:
			run.SkippedCount++
		case StatusFailed:
			run.FailedCount++
		}
	}

	slog.InfoContext(ctx, "scheduled_plans_run", "scheduleCount", run.ScheduleCount, "createdCount", run.CreatedCount,
		"existingCount", run.ExistingCount, "disabledCount", run.DisabledCount,
		"skippedCount", run.SkippedCount, "failedCount", run.FailedCount,
		"durationMs", time.Since(started).Milliseconds())

	return run, nil
}

// runSchedule makes the schedule's plan when today is its run day; false when it is not.
func runSchedule(ctx context.Context, generationStore *generation.Store, shoppingStore *shopping.Store, due schedule, now time.Time) (Result, bool) {
	result := Result{ScheduleID: due.ID, Kind: due.Kind, UserID: due.UserID, HouseholdID: due.HouseholdID}
	logger := slog.With("scheduleId", due.ID, "kind", due.Kind)
	step := "schedule"
	var planID *string

	fail := func(err error) (Result, bool) {
		result.Status, result.Step, result.PlanID, result.Message = StatusFailed, step, planID, err.Error()
		logger.ErrorContext(ctx, "scheduled_plan_failed", "step", step, "error", err.Error())
		// The draft exists, unfinished: people still hear about it, and can generate it or open its list themselves.
		if planID != nil && step != "notify" {
			if notified, err := notifyPlanCreated(ctx, *planID); err != nil {
				logger.ErrorContext(ctx, "scheduled_plan_notify_failed", "planId", *planID, "error", err.Error())
			} else {
				logger.InfoContext(ctx, "scheduled_plan_notified", "planId", *planID, "notifiedCount", notified)
				pushPlanCreated(ctx, logger, *planID)
			}
		}
		return result, true
	}

	today, err := planning.DateInTimeZone(due.TimeZone, now)
	if err != nil || due.CreateWeekday < 1 || due.CreateWeekday > 7 || due.StartWeekday < 1 || due.StartWeekday > 7 ||
		due.DayCount < planning.PlanDayCountMin || due.DayCount > planning.PlanDayCountMax {
		return fail(errors.Join(errors.New("invalid schedule"), err))
	}
	period := planning.NextScheduleRun(due.CreateWeekday, due.StartWeekday, due.DayCount, today)
	if period.RunDate != today {
		return Result{}, false
	}
	result.StartDate, result.EndDate = period.StartDate, period.EndDate

	step = "create"
	creation := dataapi.AsService(ctx, func(ctx context.Context) dataapi.Result {
		arguments, _ := json.Marshal(map[string]string{"target_schedule_id": due.ID, "plan_start_date": period.StartDate})
		return dataapi.Call(ctx, "create_scheduled_meal_plan", arguments)
	})
	if creation.Error != nil && creation.Error.Message == scheduleDisabledMessage {
		logger.InfoContext(ctx, "scheduled_plan_disabled")
		result.Status, result.StartDate, result.EndDate = StatusDisabled, "", ""
		return result, true
	}
	if creation.Error != nil && creation.Error.Message == periodSkippedMessage {
		logger.InfoContext(ctx, "scheduled_plan_skipped", "startDate", period.StartDate)
		result.Status = StatusSkipped
		return result, true
	}
	created, err := dataapi.Rows[[]struct {
		PlanID    string `json:"meal_plan_id"`
		IsCreated bool   `json:"is_created"`
	}](creation)
	switch {
	case err != nil:
		return fail(err)
	case len(created) != 1:
		return fail(fmt.Errorf("create_scheduled_meal_plan answered %d rows", len(created)))
	case !created[0].IsCreated:
		result.Status, result.PlanID = StatusExisting, &created[0].PlanID
		logger.InfoContext(ctx, "scheduled_plan_existing", "planId", created[0].PlanID)
		return result, true
	}
	planID = &created[0].PlanID

	step = "generate"
	generated, err := generationStore.Generate(ctx, *planID, generation.NewSeed(), generation.ModeFillEmpty, nil)
	if err != nil {
		return fail(err)
	}

	step = "shopping_list"
	list, err := shoppingStore.Refresh(ctx, *planID)
	if err != nil {
		return fail(err)
	}

	// Last, so the notice points at a finished draft.
	step = "notify"
	notified, err := notifyPlanCreated(ctx, *planID)
	if err != nil {
		return fail(err)
	}

	result.Status, result.PlanID, result.Generation, result.ShoppingList, result.NotifiedCount =
		StatusCreated, planID, generated.Status, list.Status, &notified
	logger.InfoContext(ctx, "scheduled_plan_created", "planId", *planID, "generation", generated.Status,
		"shoppingList", list.Status, "notifiedCount", notified)
	pushPlanCreated(ctx, logger, *planID)

	return result, true
}

type pushTarget struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
	Locale   string `json:"locale"`
}

// pushPlanCreated sends a push (X5) to every device of the people told about the plan. It is a courtesy on top of the
// in-app notice: with push off it does nothing, and a failure is logged and never fails the schedule. A device the
// push service no longer knows is forgotten.
func pushPlanCreated(ctx context.Context, logger *slog.Logger, planID string) {
	sender := services.From(ctx).Push
	if !sender.IsConfigured() {
		return
	}

	targets, err := dataapi.Rows[[]pushTarget](dataapi.AsService(ctx, func(ctx context.Context) dataapi.Result {
		arguments, _ := json.Marshal(map[string]string{"target_plan_id": planID})
		return dataapi.Call(ctx, "plan_created_push_targets", arguments)
	}))
	if err != nil {
		logger.ErrorContext(ctx, "scheduled_plan_push_failed", "planId", planID, "error", err.Error())
		return
	}

	sent, gone, failed := 0, 0, 0
	for _, target := range targets {
		err := sender.Send(ctx, push.Subscription{Endpoint: target.Endpoint, P256dh: target.P256dh, Auth: target.Auth},
			push.PlanCreated(target.Locale, planID))
		switch {
		case err == nil:
			sent++
		case errors.Is(err, push.ErrGone):
			gone++
			forgetPushEndpoint(ctx, logger, target.Endpoint)
		default:
			failed++
			logger.WarnContext(ctx, "scheduled_plan_push_failed", "planId", planID, "error", err.Error())
		}
	}
	logger.InfoContext(ctx, "scheduled_plan_pushed", "planId", planID, "sentCount", sent, "goneCount", gone, "failedCount", failed)
}

func forgetPushEndpoint(ctx context.Context, logger *slog.Logger, endpoint string) {
	result := dataapi.AsService(ctx, func(ctx context.Context) dataapi.Result {
		arguments, _ := json.Marshal(map[string]string{"target_endpoint": endpoint})
		return dataapi.Call(ctx, "delete_push_subscription_endpoint", arguments)
	})
	if result.Error != nil {
		logger.WarnContext(ctx, "push_subscription_delete_failed", "error", result.Error.Message)
	}
}

// notifyPlanCreated tells the people a plan concerns about it; create_plan_created_notifications() decides who.
func notifyPlanCreated(ctx context.Context, planID string) (int, error) {
	count, err := dataapi.Rows[int](dataapi.AsService(ctx, func(ctx context.Context) dataapi.Result {
		arguments, _ := json.Marshal(map[string]string{"target_plan_id": planID})
		return dataapi.Call(ctx, "create_plan_created_notifications", arguments)
	}))
	if err != nil {
		return 0, fmt.Errorf("notifying the members of plan %s: %w", planID, err)
	}

	return count, nil
}
