// Package calendar defines civil date boundaries shared by traffic queries and retention.
package calendar

import "time"

// Start returns the first instant of the normalized local date. When a zone
// skips the whole date, it returns the first instant on the following date.
func Start(year int, month time.Month, day int, loc *time.Location) time.Time {
	// Compute calendar arithmetic without daylight-saving transitions. Walk the
	// offset periods that can contain local midnight, earliest first. This also
	// selects the first midnight on days where the clock repeats that hour.
	wall := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	for cursor := wall.Add(-24 * time.Hour).In(loc); ; {
		_, offset := cursor.Zone()
		minimum := wall.Add(-time.Duration(offset) * time.Second).In(loc)
		if minimum.Before(cursor) {
			minimum = cursor
		}
		_, until := cursor.ZoneBounds()
		if until.IsZero() || minimum.Before(until) {
			return minimum
		}
		if !until.After(cursor) {
			// The final synthetic zone bound can coincide with the probe at a
			// year boundary; re-evaluate after the boundary.
			cursor = cursor.Add(time.Second)
		} else {
			cursor = until
		}
	}
}
