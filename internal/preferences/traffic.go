package preferences

import (
	"errors"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
)

// ErrInvalidTraffic identifies an unsupported sampling interval or history retention.
var ErrInvalidTraffic = errors.New("traffic interval must be 5, 15 or 30 seconds and retention must be 1 to 1000000 days")

// ValidateTraffic verifies persisted and requested history preferences.
func ValidateTraffic(p protocol.TrafficPreferences) error {
	if (p.IntervalSeconds != 5 && p.IntervalSeconds != 15 && p.IntervalSeconds != 30) || p.RetentionDays < 1 || p.RetentionDays > 1000000 {
		return ErrInvalidTraffic
	}
	return nil
}
