package commands

import (
	"context"
	"fmt"
	"time"

	"go.laravel.com/console"

	"app/scheduled"
)

// CreateScheduledPlans makes the plan of every enabled schedule whose run day is today on its own clock. Every run
// is safe to repeat. It replaces the Nuxt server's POST /api/cron/create-plans, so it needs no secret.
type CreateScheduledPlans struct{}

func (*CreateScheduledPlans) Name() string { return "plans:create-scheduled" }
func (*CreateScheduledPlans) Description() string {
	return "Create the meal plans that plan schedules have due today"
}

func (*CreateScheduledPlans) Run(ctx context.Context, c *console.Console) error {
	run, err := scheduled.CreatePlans(ctx, time.Now())
	if err != nil {
		return err
	}

	c.Info(fmt.Sprintf("%d schedules: %d plans created, %d existed, %d disabled, %d skipped, %d failed",
		run.ScheduleCount, run.CreatedCount, run.ExistingCount, run.DisabledCount, run.SkippedCount, run.FailedCount))
	if run.FailedCount > 0 {
		return fmt.Errorf("%d scheduled plans failed; see the log", run.FailedCount)
	}

	return nil
}
