package ui

import "time"

// SnapshotClock gives the visible page the shell's current animation frame.
type SnapshotClock struct {
	at time.Time
}

// SetSnapshotTime updates the presentation clock without changing resource state.
func (c *SnapshotClock) SetSnapshotTime(at time.Time) { c.at = at }

// SnapshotState distinguishes an unobserved resource from a confirmed empty one.
type SnapshotState struct {
	Loaded  bool
	Pending bool
	Failure string
}

// Placeholder renders the pending indicator until a resource settles.
func (c SnapshotClock) Placeholder(theme Theme, s SnapshotState, empty string) string {
	if s.Failure != "" {
		return "Unavailable: " + s.Failure
	}
	if !s.Loaded {
		return RenderPendingLabel(theme, c.at, LoadingLabel)
	}
	return empty
}

// RefreshSnapshotsMsg routes ordinary page reads through the shared scheduler.
type RefreshSnapshotsMsg struct {
	Page          PageID
	AfterMutation bool
}

// ObservedMetric avoids displaying an unobserved measurement as zero.
func ObservedMetric(value string, unknown bool) string {
	if unknown {
		return "—"
	}
	return value
}
