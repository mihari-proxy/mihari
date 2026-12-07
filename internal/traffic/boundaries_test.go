package traffic

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/mihomo"
)

func TestCollection_RapidOffOnRebuildsBaseline(t *testing.T) {
	policy := protocol.DefaultTrafficPreferences()
	policy.Enabled = true
	now := time.Now()
	s := New(Options{Path: filepath.Join(t.TempDir(), "traffic.sqlite"), Preferences: func() protocol.TrafficPreferences { return policy }})
	c := collector{Service: s, policy: policy, pending: newBatch(), a: accounting{last: now}}
	policy.Enabled = false
	s.Changed()
	policy.Enabled = true
	s.Changed()
	c.applyPolicy(t.Context(), now)
	if !c.a.last.IsZero() || c.interrupted.IsZero() {
		t.Fatal("disabled period can be charged to new interval")
	}
}

func TestAccounting_RestartCountsNewCoreAndMarksGap(t *testing.T) {
	now := time.Now()
	old := Scope{PID: 1, Started: now.Add(-time.Hour)}
	next := Scope{PID: 2, Started: now.Add(time.Second)}
	var a accounting
	b := newBatch()
	a.observe(now, old, mihomo.Connections{UploadTotal: 100}, &b)
	after := now.Add(5 * time.Second)
	a.observe(after, next, mihomo.Connections{UploadTotal: 150}, &b)
	v := b.Core[after.Truncate(time.Minute).Unix()]
	if !v.Gap || v.Upload != 150 {
		t.Fatalf("restart: %+v", v)
	}
	a.observe(after.Add(time.Second), next, mihomo.Connections{UploadTotal: 10}, &b)
	if b.Core[after.Add(time.Second).Truncate(time.Minute).Unix()].Gap != true {
		t.Fatal("reset must leave a gap")
	}
}
