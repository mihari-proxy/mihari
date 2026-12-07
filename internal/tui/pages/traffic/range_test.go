package traffic

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func TestRangesInclusiveAndMonthClamp(t *testing.T) {
	now := time.Date(2026, 3, 31, 15, 0, 31, 0, time.UTC)
	for _, tc := range []struct{ preset, start, end string }{
		{"Today", "2026-03-31 00:00", "2026-03-31 15:00"},
		{"This week", "2026-03-30 00:00", "2026-03-31 15:00"},
		{"This month", "2026-03-01 00:00", "2026-03-31 15:00"},
		{"Last day", "2026-03-30 15:01", "2026-03-31 15:00"},
		{"Last week", "2026-03-24 15:01", "2026-03-31 15:00"},
		{"Last month", "2026-02-28 15:00", "2026-03-31 15:00"},
		{"Yesterday", "2026-03-30 00:00", "2026-03-30 23:59"},
	} {
		a, b := bounds(tc.preset, now, time.Time{}, time.Time{})
		if a.Format(time.DateTime) != tc.start+":00" || b.Format(time.DateTime) != tc.end+":00" {
			t.Errorf("%s: %v .. %v", tc.preset, a, b)
		}
	}
}

func TestSpringForwardAtMidnight(t *testing.T) {
	z, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 6, 12, 0, 0, 0, z)
	for _, tc := range []struct{ rangeName, want string }{{"Today", "2026-09-06 01:00"}, {"Yesterday", "2026-09-05 00:00"}, {"This week", "2026-08-31 00:00"}} {
		from, _ := bounds(tc.rangeName, now, time.Time{}, time.Time{})
		if from.Format(minuteLayout) != tc.want {
			t.Errorf("%s start %v; want %s", tc.rangeName, from, tc.want)
		}
	}
}
