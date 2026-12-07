package traffic

import (
	"github.com/mihari-proxy/mihari/internal/traffic/calendar"
	"time"
)

func retentionCutoff(now time.Time, days int) int64 {
	return calendar.Start(now.Year(), now.Month(), now.Day()+1-days, now.Location()).Unix()
}

// Trim expired minutes from pending and queued batches before preview or retry. Retain identity
// repairs: a connection may still have usage in newer, already saved minutes.
func (b *batch) discardBefore(cutoff int64) {
	for k := range b.Facts {
		if k.Minute < cutoff {
			delete(b.Facts, k)
		}
	}
	for key, event := range b.Closures {
		if event.minute < cutoff {
			delete(b.Closures, key)
		}
	}
	for k := range b.Connections {
		if k.Minute < cutoff {
			delete(b.Connections, k)
		}
	}
	for m := range b.Core {
		if m < cutoff {
			delete(b.Core, m)
		}
	}
	gaps := b.Gaps[:0]
	for _, g := range b.Gaps {
		if g.End < cutoff {
			continue
		}
		g.Start = max(g.Start, cutoff)
		gaps = append(gaps, g)
	}
	b.Gaps = gaps
}
