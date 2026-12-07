package traffic

import "time"

const minuteLayout = "2006-01-02 15:04"

var presets = []string{"Today", "Yesterday", "This week", "Last week", "This month", "Last month", "Last day", "Custom"}

func bounds(preset string, now, from, to time.Time) (time.Time, time.Time) {
	end := now.Truncate(time.Minute)
	y, m, d := end.Date()
	midnight := time.Date(y, m, d, 0, 0, 0, 0, end.Location())
	switch preset {
	case "Yesterday":
		return midnight.AddDate(0, 0, -1), midnight.Add(-time.Minute)
	case "This week":
		return midnight.AddDate(0, 0, -int((midnight.Weekday()+6)%7)), end
	case "This month":
		return midnight.AddDate(0, 0, 1-d), end
	case "Last day":
		return end.Add(-24*time.Hour + time.Minute), end
	case "Last week":
		return end.Add(-7*24*time.Hour + time.Minute), end
	case "Last month":
		last := midnight.AddDate(0, 0, -d)
		return time.Date(last.Year(), last.Month(), min(d, last.Day()), end.Hour(), end.Minute(), 0, 0, end.Location()), end
	case "Custom":
		return from, to
	default:
		return midnight, end
	}
}
