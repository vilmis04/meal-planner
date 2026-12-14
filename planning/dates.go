package planning

import (
	"math"
	"time"
)

// Dates are plain "YYYY-MM-DD" strings, as Postgres `date` returns them; day arithmetic is done in UTC, so a plan
// never shifts by a day across time zones or daylight saving changes.
const isoDateLayout = "2006-01-02"

func parseISODate(isoDate string) time.Time {
	date, err := time.ParseInLocation(isoDateLayout, isoDate, time.UTC)
	if err != nil {
		return time.Time{}
	}

	return date
}

func AddDays(isoDate string, days int) string {
	return parseISODate(isoDate).AddDate(0, 0, days).Format(isoDateLayout)
}

// IsoWeekday is 1 for Monday to 7 for Sunday.
func IsoWeekday(isoDate string) int {
	weekday := int(parseISODate(isoDate).Weekday())
	if weekday == 0 {
		return 7
	}

	return weekday
}

// DaysBetween is the whole days from earlierDate to laterDate; negative when earlierDate is the later one.
func DaysBetween(earlierDate, laterDate string) int {
	return int(math.Round(parseISODate(laterDate).Sub(parseISODate(earlierDate)).Hours() / 24))
}

func IsISODate(value string) bool {
	date, err := time.ParseInLocation(isoDateLayout, value, time.UTC)

	return err == nil && date.Format(isoDateLayout) == value
}
