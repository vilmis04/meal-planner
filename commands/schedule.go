package commands

import (
	"context"

	"go.laravel.com/schedule"
)

func Schedule(ctx context.Context, s *schedule.Schedule) {
	// Every run is safe to repeat, so hourly also covers a schedule enabled late in its run day...
	s.Command("plans:create-scheduled").Hourly().WithoutOverlapping()
}
