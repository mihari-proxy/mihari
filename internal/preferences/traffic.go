package preferences

import (
	"errors"
	"fmt"
	"slices"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
)

// ErrInvalidTraffic identifies an unsupported sampling interval or history retention.
var ErrInvalidTraffic = fmt.Errorf("traffic interval must be one of %v seconds and retention must be 1 to %d days", protocol.TrafficIntervals(), protocol.MaxTrafficRetentionDays)

// ErrConflictingTrafficFields indicates a request supplying two values for the same view setting.
var ErrConflictingTrafficFields = errors.New("provide either traffic or traffic_include_lan, not both")

// ValidateTraffic verifies persisted and requested history preferences.
func ValidateTraffic(p protocol.TrafficPreferences) error {
	intervals := protocol.TrafficIntervals()
	if !slices.Contains(intervals[:], p.IntervalSeconds) || !protocol.ValidTrafficRetention(p.RetentionDays) {
		return ErrInvalidTraffic
	}
	return nil
}
