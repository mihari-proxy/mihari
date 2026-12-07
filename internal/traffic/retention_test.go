package traffic

import (
	"net/netip"
	"path/filepath"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/mihomo"
)

func TestRetention_FailedWriteCrossingMidnight(t *testing.T) {
	at := time.Date(2026, 11, 29, 23, 59, 0, 0, time.FixedZone("UTC+09", 9*3600))
	policy := protocol.DefaultTrafficPreferences()
	policy.Enabled = true
	policy.RetentionDays = 1
	c := collector{Service: New(Options{Path: filepath.Join(t.TempDir(), "traffic.db"), Preferences: func() protocol.TrafficPreferences { return policy }}), policy: policy, pending: newBatch()}
	if err := c.open(true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.db.db.Close(); err != nil {
			t.Error(err)
		}
	})
	observe := func(minute time.Time, bytes int64) {
		v := protocol.TrafficBytes{Download: bytes}
		f := fact{Minute: minute.Unix(), Dimensions: Dimensions{Kind: "local", ProgramKey: "app", Program: "App", Outbound: "proxy"}}
		c.pending.Facts[f] = v
		c.pending.Core[f.Minute] = bucket{TrafficBytes: v}
		c.pending.Seen = minute
		c.seen = minute
	}
	// Make a real SQLite transaction fail after its usage rows have been inserted.
	if _, err := c.db.db.Exec("CREATE TRIGGER fail_counter BEFORE INSERT ON counters BEGIN SELECT RAISE(ABORT,'simulated disk write failure'); END"); err != nil {
		t.Fatal(err)
	}
	observe(at, 17)
	c.flush(t.Context(), at)
	if c.saveError == "" || len(c.writes) != 1 {
		t.Fatal("failed batch did not remain queued")
	}
	current := at.Add(time.Minute)
	observe(current, 23)
	c.pending.Gaps = append(c.pending.Gaps, gap{Start: at.Unix(), End: current.Unix()})
	c.prune(t.Context(), current, true)
	query := protocol.TrafficQuery{From: at, To: current, Group: "program", Sort: "total", Outbound: "proxy"}
	verify := func(label string) {
		t.Helper()
		r, err := c.query(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		if r.Core.Download != 23 || r.Filtered.Download != 23 || !r.Earliest.Equal(current) || len(r.Trend) != 1 || !r.Trend[0].Gap || r.Trend[0].Minute != current.Unix() {
			t.Fatalf("%s: expired history visible %+v", label, r)
		}
	}
	verify("pending preview")
	if _, err := c.db.db.Exec("DROP TRIGGER fail_counter"); err != nil {
		t.Fatal(err)
	}
	c.flush(t.Context(), current)
	if len(c.writes) != 0 || c.saveError != "" {
		t.Fatalf("retry failed: %s", c.saveError)
	}
	verify("saved after recovery")
}

func TestRetention_PersistedGapsStartAtCutoff(t *testing.T) {
	h, err := openHistory(filepath.Join(t.TempDir(), "traffic.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.db.Close(); err != nil {
			t.Error(err)
		}
	})
	cut := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	prev := cut.Add(-time.Minute)
	b := newBatch()
	b.Gaps = []gap{{Start: prev.Unix(), End: cut.Unix(), Stopped: true}}
	if err := h.save(t.Context(), "gap", b, cut); err != nil {
		t.Fatal(err)
	}
	if err := h.prune(t.Context(), cut, 1); err != nil {
		t.Fatal(err)
	}
	r, err := h.report(t.Context(), protocol.TrafficQuery{From: prev, To: cut, Group: "program", Sort: "total", Outbound: "all"})
	if err != nil || len(r.Trend) != 1 || r.Trend[0].Minute != cut.Unix() || !r.Trend[0].Stopped {
		t.Fatalf("pruned gap %+v err=%v", r.Trend, err)
	}
}

func TestRetention_MaximumDaysKeepsOldHistory(t *testing.T) {
	h, err := openHistory(filepath.Join(t.TempDir(), "traffic.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.db.Close(); err != nil {
			t.Error(err)
		}
	})
	old := time.Date(1700, 1, 1, 0, 0, 0, 0, time.UTC)
	b := newBatch()
	b.Core[old.Unix()] = bucket{TrafficBytes: protocol.TrafficBytes{Upload: 7}}
	if err := h.save(t.Context(), "old", b, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := h.prune(t.Context(), time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC), 1000000); err != nil {
		t.Fatal(err)
	}
	r, err := h.report(t.Context(), protocol.TrafficQuery{From: old, To: old, Group: "program", Sort: "total", Outbound: "all"})
	if err != nil || r.Core.Upload != 7 {
		t.Fatalf("maximum retention expired old history: %+v %v", r.Core, err)
	}
}

func TestRetention_LocalDateAtMidnightTransition(t *testing.T) {
	z, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 6, 12, 0, 0, 0, z)
	for days, want := range map[int]string{1: "2026-09-06 01:00", 30: "2026-08-08 00:00"} {
		got := time.Unix(retentionCutoff(now, days), 0).In(z).Format("2006-01-02 15:04")
		if got != want {
			t.Errorf("%d days: got %v; want %s", days, got, want)
		}
	}
}

func TestRetention_DelayedSnapshotAfterMidnightPrune(t *testing.T) {
	at := time.Date(2026, 12, 7, 23, 59, 59, 0, time.UTC)
	finish := at.Add(2 * time.Second)
	policy := protocol.DefaultTrafficPreferences()
	policy.RetentionDays, policy.Enabled = 1, true
	c := collector{Service: New(Options{Path: filepath.Join(t.TempDir(), "traffic.db"), Preferences: func() protocol.TrafficPreferences { return policy }}), policy: policy, pending: newBatch()}
	if err := c.open(true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.db.db.Close(); err != nil {
			t.Error(err)
		}
	})
	scope := Scope{PID: 1, Started: at.Add(-time.Hour), ObservedAt: at, Networks: []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24")}}
	c.a.observe(at.Add(-time.Second), scope, mihomo.Connections{}, &c.pending)
	c.prune(t.Context(), finish, true)
	c.sampleCancel = func() {}
	snap := mihomo.Connections{UploadTotal: 100, Connections: []mihomo.Connection{{ID: "late", Start: at, Upload: 100, Metadata: mihomo.ConnectionMetadata{SourceIP: "192.168.1.10", Process: "client"}}}}
	c.accept(t.Context(), sample{scope: scope, data: snap, finished: finish})
	if !c.seen.Equal(at) || !c.lastFinish.Equal(finish) {
		t.Errorf("sample time %v, scheduling finish %v", c.seen, c.lastFinish)
	}
	query := protocol.TrafficQuery{Group: "program", IncludeLAN: true, Outbound: "all", Sort: "total", From: at, To: finish}
	verify := func(label string) {
		t.Helper()
		r, err := c.query(t.Context(), query)
		if err != nil || !r.Earliest.IsZero() || r.Core.Upload != 0 || r.Filtered.Upload != 0 || r.Count != 0 || len(r.Trend) != 0 || len(c.pending.Connections) != 0 {
			t.Fatalf("%s contains expired snapshot %+v, %v", label, r, err)
		}
	}
	verify("preview")
	c.flush(t.Context(), finish)
	verify("durable")
}
