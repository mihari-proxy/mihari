package integration

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	controlclient "github.com/mihari-proxy/mihari/internal/control/client"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	transporttest "github.com/mihari-proxy/mihari/internal/control/transport/testutil"
	"github.com/mihari-proxy/mihari/internal/daemon"
	"github.com/mihari-proxy/mihari/internal/mihomo"
	"github.com/mihari-proxy/mihari/internal/platform"
	"github.com/mihari-proxy/mihari/internal/preferences"
	runtimeapi "github.com/mihari-proxy/mihari/internal/runtime"
	"github.com/mihari-proxy/mihari/internal/state"
	"github.com/mihari-proxy/mihari/internal/supervisor"
	"github.com/mihari-proxy/mihari/internal/sysproxy"
	"github.com/mihari-proxy/mihari/internal/tundetect"
)

type trafficTestSupervisor struct{ ready chan struct{} }

func (s trafficTestSupervisor) Run(ctx context.Context) error {
	close(s.ready)
	<-ctx.Done()
	return nil
}
func (trafficTestSupervisor) Restart(context.Context) error { return nil }

func startHistoryDaemon(t *testing.T, dir string, core *httptest.Server, resolve func(context.Context, []platform.TrafficProcessRequest) map[string]platform.TrafficProcessMatch) (*controlclient.Client, string, func()) {
	t.Helper()
	prefs, err := preferences.Open(filepath.Join(dir, "preferences.json"))
	if err != nil {
		t.Fatal(err)
	}
	st := state.NewStore(state.Snapshot{Health: "ok"})
	sup := trafficTestSupervisor{make(chan struct{})}
	manager := runtimeapi.New(runtimeapi.Options{Store: st, Preferences: prefs, TrafficPath: filepath.Join(dir, "history.db"), Controller: mihomo.NewClient(core.URL, "core-test", core.Client()), ResolveTrafficProcesses: resolve, Supervisor: sup, BinaryExists: func() bool { return true }, SysProxy: &sysproxy.FakeBackend{}, TunDetect: &tundetect.FakeBackend{}})
	endpoint := transporttest.Endpoint(t)
	ctx, cancel := context.WithCancel(t.Context())
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- daemon.Run(ctx, daemon.Options{Endpoint: endpoint, Token: "traffic-test", Store: st, Runtime: manager, Ready: ready})
	}()
	stop := sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("stop history daemon: %v", err)
			}
		case <-time.After(8 * time.Second):
			t.Error("history daemon did not stop")
		}
	})
	t.Cleanup(stop)
	for _, ch := range []chan struct{}{ready, sup.ready} {
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatal("history daemon did not start")
		}
	}
	manager.Observe(supervisor.Observation{Status: supervisor.StatusRunning, PID: 42, StartedAt: time.Now().Add(-time.Hour)})
	return controlclient.New(endpoint, "traffic-test"), endpoint, stop
}

func TestTrafficHistory_IPCStopDrainsAttributionAndPreservesSQLite(t *testing.T) {
	dir := t.TempDir()
	var reads atomic.Int64
	const numConnections = 130 // Crosses the process identification batch boundary.
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/connections" || r.Header.Get("Authorization") != "Bearer core-test" {
			http.Error(w, "unexpected fake-core request", http.StatusUnauthorized)
			return
		}
		snap := mihomo.Connections{DownloadTotal: 100}
		if reads.Add(1) > 1 {
			for i := range numConnections {
				path := "/synthetic/browser"
				switch {
				case i == numConnections-1:
					path = "/synthetic/tool-suite/bin/helper"
				case i >= numConnections-4:
					path = "/synthetic/tool-suite/bin/updater"
				}
				c := mihomo.Connection{ID: strconv.Itoa(i), Start: time.Now(), Download: 5, Rule: "Domain", RulePay: "sample.test", Chains: []string{"node", "group"}, Metadata: mihomo.ConnectionMetadata{Network: "tcp", SourceIP: "127.0.0.1", SourcePort: strconv.Itoa(21000 + i), Host: "sample.test", ProcessPath: path}}
				snap.Connections = append(snap.Connections, c)
			}
			snap.DownloadTotal += numConnections*5 + 50 // Includes unobserved short connections.
		}
		if err := json.NewEncoder(w).Encode(snap); err != nil && r.Context().Err() == nil {
			t.Errorf("fake core response: %v", err)
		}
	}))
	defer core.Close()
	entered := make(chan struct{})
	unblock := make(chan struct{})
	release := sync.OnceFunc(func() { close(unblock) })
	defer release()
	var mu sync.Mutex
	attempted := map[string]int{}
	markEntered := sync.OnceFunc(func() { close(entered) })
	resolve := func(ctx context.Context, requests []platform.TrafficProcessRequest) map[string]platform.TrafficProcessMatch {
		markEntered()
		select {
		case <-unblock:
		case <-ctx.Done():
			return nil
		}
		out := map[string]platform.TrafficProcessMatch{}
		mu.Lock()
		defer mu.Unlock()
		for _, r := range requests {
			attempted[r.Key]++
			port, err := strconv.Atoi(r.SourcePort)
			if err != nil {
				t.Errorf("source port: %v", err)
			}
			if port%2 == 0 {
				out[r.Key] = platform.TrafficProcessMatch{Instance: "PID 42 · synthetic start"}
			}
		}
		return out
	}
	c, endpoint, stop := startHistoryDaemon(t, dir, core, resolve)
	// Keep the test deadline below both explicit tick intervals.
	ctx, cancel := context.WithTimeout(t.Context(), 14*time.Second)
	defer cancel()
	now := time.Now()
	q := protocol.TrafficQuery{From: now.Add(-time.Minute), To: now.Add(time.Minute), Group: "process", Sort: "total", Outbound: "proxy"}
	_, err := controlclient.New(endpoint, "wrong-token").TrafficHistory(ctx, q)
	var api protocol.APIError
	if !errors.As(err, &api) || api.Code != protocol.CodePermissionDenied {
		t.Fatalf("unexpected authentication result: %v", err)
	}
	policy := protocol.DefaultTrafficPreferences()
	// Force observations through policy changes, independently of the production default.
	policy.IntervalSeconds = 30
	apply := func(id string) {
		t.Helper()
		if _, err := c.UpdateTUIPreferences(ctx, protocol.UpdateTUIPreferencesRequest{OperationID: id, Traffic: &policy}); err != nil {
			t.Fatal(err)
		}
	}
	waitReport := func(accept func(protocol.TrafficReport) bool) protocol.TrafficReport {
		t.Helper()
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			r, err := c.TrafficHistory(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			if accept(r) {
				return r
			}
			select {
			case <-tick.C:
			case <-ctx.Done():
				t.Fatalf("history condition timed out: %+v", r)
			}
		}
	}
	policy.Enabled = true
	apply("enable-history")
	waitReport(func(r protocol.TrafficReport) bool { return r.Enabled && !r.LastSample.IsZero() })
	// Changing interval triggers a fresh snapshot without waiting for a wall-clock tick.
	policy.IntervalSeconds = 15
	apply("change-interval")
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("no process identification attempt")
	}
	preview := waitReport(func(r protocol.TrafficReport) bool { return r.Core.Download == 700 && r.Filtered.Download == 650 })
	if len(preview.Rows) != 1 || preview.Rows[0].Label != "Unknown process instance" {
		t.Fatalf("pending attribution: %+v", preview)
	}
	policy.Enabled = false
	apply("stop-history")
	waitReport(func(r protocol.TrafficReport) bool { return !r.Enabled && !r.LastSaved.IsZero() })
	release()
	repaired := waitReport(func(r protocol.TrafficReport) bool {
		for _, row := range r.Rows {
			if row.Label == "PID 42 · synthetic start" && row.Download == 325 {
				return true
			}
		}
		return false
	})
	verify := func(r protocol.TrafficReport) {
		t.Helper()
		if r.Enabled || !r.LastSample.Equal(preview.LastSample) || r.LastSaved.IsZero() || r.Core.Download != 700 || r.Filtered.Download != 650 || len(r.Rows) != 2 {
			t.Fatalf("closed history: %+v", r)
		}
		rows := map[string]int64{}
		for _, row := range r.Rows {
			rows[row.Label] = row.Download
		}
		if rows["Unknown process instance"] != 325 || rows["PID 42 · synthetic start"] != 325 {
			t.Fatalf("wrong row totals: %v", rows)
		}
	}
	verify(repaired)
	mu.Lock()
	if len(attempted) != numConnections {
		t.Errorf("attempted %d connections; want %d", len(attempted), numConnections)
	}
	for _, count := range attempted {
		if count != 1 {
			t.Errorf("duplicate attempt count %d", count)
			break
		}
	}
	mu.Unlock()
	stop()
	c, _, _ = startHistoryDaemon(t, dir, core, resolve)
	reopened, err := c.TrafficHistory(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	verify(reopened)
	t.Run("program search before pagination over persisted history", func(t *testing.T) {
		query := q
		query.Group, query.Offset, query.Limit = "program", 0, 1
		page := func() protocol.TrafficReport {
			t.Helper()
			report, err := c.TrafficHistory(ctx, query)
			if err != nil {
				t.Fatal(err)
			}
			return report
		}
		original := page()
		if original.Count != 3 || len(original.Rows) != 1 || original.Rows[0].Label != "/synthetic/browser" || len(original.Trend) == 0 {
			t.Fatalf("unsearched first page: %+v", original)
		}
		// Only a parent directory matches. Both programs were on later pages.
		query.Search = "TOOL-SUITE"
		for offset, want := range []struct {
			path  string
			bytes int64
		}{{"/synthetic/tool-suite/bin/updater", 15}, {"/synthetic/tool-suite/bin/helper", 5}} {
			query.Offset = offset
			report := page()
			if report.Count != 2 || len(report.Rows) != 1 || report.Rows[0].Label != want.path || report.Rows[0].Download != want.bytes {
				t.Fatalf("search page %d: %+v", offset+1, report)
			}
			if report.Filtered != original.Filtered || report.Core != original.Core || report.UnknownSource != original.UnknownSource || !slices.Equal(report.Trend, original.Trend) {
				t.Fatalf("search changed summary or trend: %+v; before: %+v", report, original)
			}
		}
	})
	t.Run("sampled connection details after daemon restart", func(t *testing.T) {
		query := q
		query.Group = "connection"
		query.Filters = map[string]string{"program": "path:/synthetic/tool-suite/bin/helper"}
		report, err := c.TrafficHistory(ctx, query)
		if err != nil || report.Count != 1 || len(report.Connections) != 1 {
			t.Fatalf("persisted connection count %d, err %v", report.Count, err)
		}
		item := report.Connections[0]
		conn := item.Connection
		if item.Download != 5 || conn.ID != "129" || conn.Download != 5 || conn.Metadata.Host != "sample.test" || conn.RulePay != "sample.test" || !slices.Equal(conn.Chains, []string{"node", "group"}) || !item.LastObserved.Equal(preview.LastSample) {
			t.Fatalf("unexpected historical connection: %+v", item)
		}
	})
	if got := reads.Load(); got != 2 {
		t.Fatalf("sampled after stopping: %d snapshots", got)
	}
}
