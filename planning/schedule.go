package planning

import (
	"time"
	// Containers often lack the zone database; the scheduled plans command needs every schedule's own clock.
	_ "time/tzdata"
)

// ScheduleRun is a schedule's run day and the period of the plan that run makes.
type ScheduleRun struct {
	RunDate   string
	StartDate string
	EndDate   string
}

// NextScheduleRun is the run on fromDate or the first one after it, and the plan it makes: from the first start
// weekday after the run day (a week later when it is the same weekday), for dayCount days.
func NextScheduleRun(createWeekday, startWeekday, dayCount int, fromDate string) ScheduleRun {
	runDate := AddDays(fromDate, daysUntilWeekday(IsoWeekday(fromDate), createWeekday))
	untilStart := daysUntilWeekday(createWeekday, startWeekday)
	if untilStart == 0 {
		untilStart = 7
	}
	startDate := AddDays(runDate, untilStart)

	return ScheduleRun{RunDate: runDate, StartDate: startDate, EndDate: AddDays(startDate, dayCount-1)}
}

// DateInTimeZone is the calendar date on a time zone's clock at instant, as "YYYY-MM-DD".
func DateInTimeZone(timeZone string, instant time.Time) (string, error) {
	location, err := time.LoadLocation(timeZone)
	if err != nil {
		return "", err
	}

	return instant.In(location).Format(isoDateLayout), nil
}

// daysUntilWeekday is 0 to 6 days from one ISO weekday to the next given one.
func daysUntilWeekday(fromWeekday, toWeekday int) int {
	return (toWeekday - fromWeekday + 7) % 7
}
