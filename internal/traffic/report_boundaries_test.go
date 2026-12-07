package traffic

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
)

func TestReport_InclusiveMinuteBucketsAndGapHistory(t *testing.T) {
	h, err := openHistory(filepath.Join(t.TempDir(), "traffic.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.db.Close(); err != nil {
			t.Error(err)
		}
	})
	at := time.Now().Truncate(time.Minute)
	end := at.Add(59 * time.Minute)
	b := newBatch()
	b.Gaps = []gap{makeGap(at, end, false)}
	q := protocol.TrafficQuery{Group: "program", Sort: "total", Outbound: "all", From: at, To: end, Points: 60}
	report, err := h.report(t.Context(), q, b)
	if err != nil || !report.Earliest.Equal(at) || len(report.Trend) != 60 || report.Trend[59].Minute != end.Unix() {
		t.Fatalf("60 minutes: %+v, %v", report, err)
	}
}

func TestCollection_InterruptedThenDisabledKeepsBothGaps(t *testing.T) {
	at := time.Now().Truncate(time.Minute).Add(-5 * time.Minute)
	p := protocol.DefaultTrafficPreferences()
	s := New(Options{Path: filepath.Join(t.TempDir(), "traffic.sqlite"), Preferences: func() protocol.TrafficPreferences { return p }})
	prev := p
	prev.Enabled = true
	c := collector{Service: s, policy: prev, seen: at, interrupted: at, pending: newBatch()}
	stop := at.Add(3 * time.Minute)
	c.applyPolicy(t.Context(), stop)
	t.Cleanup(func() {
		if c.db != nil {
			if err := c.db.db.Close(); err != nil {
				t.Error(err)
			}
		}
	})
	q := protocol.TrafficQuery{Group: "program", Sort: "total", Outbound: "all", From: at, To: stop.Add(time.Minute)}
	report, err := c.query(t.Context(), q)
	if err != nil || len(report.Trend) < 5 || !report.Trend[0].Gap || report.Trend[0].Stopped || !report.Trend[4].Stopped {
		t.Fatalf("outage followed by stop: %+v %v", report, err)
	}
}

func TestOpenDisabledHistoryMarksRestoredGapAsStopped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traffic.sqlite")
	h, err := openHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	b := newBatch()
	b.Seen = time.Now().Add(-time.Hour)
	if err = h.save(t.Context(), "seed", b, b.Seen); err != nil {
		t.Fatal(err)
	}
	if err = h.db.Close(); err != nil {
		t.Fatal(err)
	}
	c := collector{Service: New(Options{Path: path}), policy: protocol.DefaultTrafficPreferences()}
	if err = c.open(false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.db.db.Close(); err != nil {
			t.Error(err)
		}
	})
	if !c.stopped.Equal(b.Seen) || !c.interrupted.Equal(b.Seen) {
		t.Fatalf("restart gap: stopped=%s interrupted=%s", c.stopped, c.interrupted)
	}
}
