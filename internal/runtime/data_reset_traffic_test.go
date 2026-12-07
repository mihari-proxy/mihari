package runtime

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/mihomo"
	"github.com/mihari-proxy/mihari/internal/preferences"
	"github.com/mihari-proxy/mihari/internal/traffic"
)

func TestDataReset_CancelsPendingTrafficSample(t *testing.T) {
	dir := t.TempDir()
	prefs, err := preferences.Open(filepath.Join(dir, "tui.json"))
	if err != nil {
		t.Fatal(err)
	}
	policy := protocol.DefaultTrafficPreferences()
	policy.Enabled = true
	if _, err = prefs.Update(t.Context(), preferences.Update{Traffic: &policy}); err != nil {
		t.Fatal(err)
	}
	m := newTestManager(Options{BusinessReset: &resetFailureStore{}, Preferences: prefs})
	m.sysProxy = nil
	started := make(chan struct{})
	stopped := make(chan struct{})
	m.trafficHistory = traffic.New(traffic.Options{Path: filepath.Join(dir, "traffic.sqlite"), Preferences: func() protocol.TrafficPreferences { return m.TUIPreferences().Traffic }, Sample: func(ctx context.Context) (traffic.Scope, mihomo.Connections, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return traffic.Scope{}, mihomo.Connections{}, ctx.Err()
	}})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); m.trafficHistory.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("sampler did not start")
	}
	req := protocol.DataResetRequest{Digest: "fixture", Confirm: true, ConfirmAgain: true}
	if _, err = m.ResetBusinessData(t.Context(), Operation{ID: "reset-traffic"}, req); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("reset did not cancel in-flight sampling")
	}
	if m.TUIPreferences().Traffic.Enabled {
		t.Fatal("traffic remained enabled")
	}
}
