package traffic

import "time"

func retentionCutoff(now time.Time, days int) int64 {
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	return midnight.AddDate(0, 0, 1-days).Unix()
}

// Trim the same minute ranges from pending and durable history. Retain identity
// repairs: a connection may still have usage in newer, already saved minutes.
func (b *batch) discardBefore(cutoff int64) {
	for k := range b.Facts {
		if k.Minute < cutoff {
			delete(b.Facts, k)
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
