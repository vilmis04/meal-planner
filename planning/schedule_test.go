package planning

import (
	"testing"
	"time"
)

// The cases of shared/utils/planSchedule.test.ts, which the TypeScript held the run days to.
func TestNextScheduleRun(t *testing.T) {
	cases := []struct {
		name                                  string
		createWeekday, startWeekday, dayCount int
		from                                  string
		want                                  ScheduleRun
	}{
		{"the design's plan", 6, 1, 7, "2025-10-20", ScheduleRun{"2025-10-25", "2025-10-27", "2025-11-02"}},
		{"today when today is the weekday", 6, 1, 7, "2025-10-25", ScheduleRun{"2025-10-25", "2025-10-27", "2025-11-02"}},
		{"next week from the day after", 6, 1, 7, "2025-10-26", ScheduleRun{"2025-11-01", "2025-11-03", "2025-11-09"}},
		{"a week later on the run's weekday", 1, 1, 7, "2026-11-09", ScheduleRun{"2026-11-09", "2026-11-16", "2026-11-22"}},
		{"the next day", 7, 1, 14, "2026-11-09", ScheduleRun{"2026-11-15", "2026-11-16", "2026-11-29"}},
		{"a weekday before the run's", 5, 2, 1, "2026-11-09", ScheduleRun{"2026-11-13", "2026-11-17", "2026-11-17"}},
		{"across years", 6, 1, 7, "2026-12-30", ScheduleRun{"2027-01-02", "2027-01-04", "2027-01-10"}},
	}

	for _, test := range cases {
		if got := NextScheduleRun(test.createWeekday, test.startWeekday, test.dayCount, test.from); got != test.want {
			t.Errorf("%s: %+v, want %+v", test.name, got, test.want)
		}
	}
}

func TestDateInTimeZone(t *testing.T) {
	lateFriday := time.Date(2026, 11, 13, 22, 30, 0, 0, time.UTC)
	noon := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		zone    string
		instant time.Time
		want    string
	}{
		{"Europe/Vilnius", lateFriday, "2026-11-14"},
		{"America/New_York", lateFriday, "2026-11-13"},
		{"UTC", lateFriday, "2026-11-13"},
		{"Pacific/Kiritimati", noon, "2026-11-14"},
		{"Pacific/Pago_Pago", noon, "2026-11-13"},
	}

	for _, test := range cases {
		got, err := DateInTimeZone(test.zone, test.instant)
		if err != nil || got != test.want {
			t.Errorf("%s: %q (%v), want %q", test.zone, got, err, test.want)
		}
	}
	if _, err := DateInTimeZone("Mars/Olympus", noon); err == nil {
		t.Error("an unknown zone was accepted")
	}
}
