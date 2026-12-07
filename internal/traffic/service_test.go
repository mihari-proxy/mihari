package traffic

import (
	"context"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/mihomo"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestCollection_DisablingDuringSampleDiscardsLateResult(t *testing.T) {
	var on atomic.Bool
	on.Store(true)
	started := make(chan struct{})
	cancelled := make(chan struct{})
	service := New(Options{Path: filepath.Join(t.TempDir(), "traffic.db"), Preferences: func() protocol.TrafficPreferences {
		p := protocol.DefaultTrafficPreferences()
		p.Enabled = on.Load()
		return p
	}, Sample: func(ctx context.Context) (Scope, mihomo.Connections, error) {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return Scope{PID: 1}, mihomo.Connections{UploadTotal: 555}, nil
	}})
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { service.Run(ctx); close(done) }()
	defer func() { stop(); <-done }()
	select {
	case <-started:
	case <-time.After(time.Second * 3):
		t.Fatal("sample did not start")
	}
	on.Store(false)
	service.Changed()
	select {
	case <-cancelled:
	case <-time.After(time.Second * 3):
		t.Fatal("sample continued after disable")
	}
	now := time.Now()
	// Wait for the owner to consume the worker's late successful result.
	for {
		observed := make(chan bool, 1)
		select {
		case service.queries <- queryRequest{run: func(c *collector) { observed <- c.sampleCancel == nil }}:
		case <-t.Context().Done():
			t.Fatal("owner stopped")
		}
		if <-observed {
			break
		}
	}
	report, err := service.Query(t.Context(), protocol.TrafficQuery{From: now, To: now, Group: "program", Sort: "total", Outbound: "all"})
	if err != nil || report.Enabled || !report.LastSample.IsZero() {
		t.Fatalf("late publication: %+v %v", report, err)
	}
}
