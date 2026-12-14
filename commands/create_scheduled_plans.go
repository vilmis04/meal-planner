package commands

import (
	"context"

	"go.laravel.com/console"
)

// CreateScheduledPlans makes the plan of every enabled schedule whose run day is today on its own clock. Every run
// is safe to repeat.
type CreateScheduledPlans struct{}

func (*CreateScheduledPlans) Name() string { return "plans:create-scheduled" }
func (*CreateScheduledPlans) Description() string {
	return "Create the meal plans that plan schedules have due today"
}

func (*CreateScheduledPlans) Run(ctx context.Context, c *console.Console) error {
	return nil
}
