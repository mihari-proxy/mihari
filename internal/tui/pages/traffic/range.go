package traffic

import (
	"github.com/mihari-proxy/mihari/internal/traffic/calendar"
	"time"
)

const minuteLayout = "2006-01-02 15:04"

var presets = []string{"Today", "Yesterday", "This week", "Last week", "This month", "Last month", "Last day", "Custom"}

func bounds(preset string, now, from, to time.Time) (time.Time, time.Time) {
	end := now.Truncate(time.Minute)
	y, m, d := end.Date()
	start := func(day int) time.Time { return calendar.Start(y, m, day, end.Location()) }
	switch preset {
	case "Yesterday":
		return start(d - 1), start(d).Add(-time.Minute)
	case "This week":
		return start(d - int((end.Weekday()+6)%7)), end
	case "This month":
		return start(1), end
	case "Last day":
		return end.Add(-24*time.Hour + time.Minute), end
	case "Last week":
		return end.Add(-7*24*time.Hour + time.Minute), end
	case "Last month":
		last := time.Date(y, m, 0, 0, 0, 0, 0, time.UTC)
		return time.Date(last.Year(), last.Month(), min(d, last.Day()), end.Hour(), end.Minute(), 0, 0, end.Location()), end
	case "Custom":
		return from, to
	default:
		return start(d), end
	}
}
