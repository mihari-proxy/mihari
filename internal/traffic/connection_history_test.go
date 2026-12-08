package traffic

import (
	"database/sql"
	"errors"
	"github.com/mihari-proxy/mihari/internal/platform"
	"net/netip"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/mihomo"
)

func TestConnectionHistory_ObservationOverlayAndRepair(t *testing.T) {
	at := time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC)
	h, err := openHistory(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.db.Close(); err != nil {
			t.Error(err)
		}
	})
	scope := Scope{PID: 7, Started: at.Add(-time.Hour)}
	c := mihomo.Connection{ID: "conn", Start: at.Add(-time.Hour), Download: 100, Rule: "DOMAIN", Chains: []string{"JP"}, Metadata: mihomo.ConnectionMetadata{SourceIP: "127.0.0.1", Host: "site.example", Process: "firefox"}}
	var a accounting
	b := newBatch()
	observe := func(stamp time.Time, target *batch) {
		a.observe(stamp, scope, mihomo.Connections{DownloadTotal: c.Download, Connections: []mihomo.Connection{c}}, target)
	}
	observe(at, &b)
	c.Download = 120
	observe(at.Add(time.Second), &b)
	if err := h.save(t.Context(), "batch", b, at); err != nil {
		t.Fatal(err)
	}
	if err := h.save(t.Context(), "batch", b, at); err != nil {
		t.Fatal(err)
	}
	pending := newBatch()
	c.Download = 130
	observe(at.Add(time.Minute), &pending)
	last := at.Add(time.Minute + time.Second)
	observe(last, &pending)
	pending.Resolved[connectionKey(scope, c.ID)] = platform.TrafficProcessMatch{Instance: "pid7"}
	q := protocol.TrafficQuery{From: at, To: last, Group: "connection", Sort: "total", Outbound: "proxy", Filters: map[string]string{"program": "name:firefox", "process": "pid7"}}
	r, err := h.report(t.Context(), q, pending)
	if err != nil || r.Count != 1 {
		t.Fatalf("count %d, err %v", r.Count, err)
	}
	assertDetail := func(r protocol.TrafficReport, download, cumulative int64, seen time.Time) {
		t.Helper()
		if len(r.Connections) != 1 {
			t.Fatalf("connection page %v", r.Connections)
		}
		actual := r.Connections[0]
		if actual.Connection.ID != "conn" || actual.Download != download || actual.Connection.Download != cumulative || actual.Connection.Metadata.Host != "site.example" || !actual.LastObserved.Equal(seen) || !actual.Connection.ClosedAt.IsZero() || actual.Connection.Rule != "DOMAIN" || r.Filtered.Download != download {
			t.Fatalf("wrong sampled details %+v, total %+v", actual, r.Filtered)
		}
	}
	assertDetail(r, 30, 130, last)
	q.To = at
	r, err = h.report(t.Context(), q, pending)
	if err != nil {
		t.Fatal(err)
	}
	assertDetail(r, 20, 120, at.Add(time.Second))
	if r.Connections[0].Connection.DownloadSpeed != 20 {
		t.Fatalf("download rate = %d, want 20 B/s", r.Connections[0].Connection.DownloadSpeed)
	}
	// A snapshot written by a daemon without rate support is a plain Connection.
	if _, err := h.db.Exec("UPDATE connection_usage SET snapshot=?", `{"id":"conn","upload":0,"download":120,"metadata":{"host":"site.example"}}`); err != nil {
		t.Fatal(err)
	}
	legacy, err := h.report(t.Context(), q, pending)
	if err != nil || len(legacy.Connections) != 1 || legacy.Connections[0].RateObserved || legacy.Connections[0].Connection.Metadata.Host != "site.example" {
		t.Fatalf("legacy snapshot: %+v, %v", legacy, err)
	}
	q.To = last
	if err := h.save(t.Context(), "second", pending, last); err != nil {
		t.Fatal(err)
	}
	r, err = h.report(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	assertDetail(r, 30, 130, last)
	q.Offset = 1
	r, err = h.report(t.Context(), q)
	if err != nil || r.Count != 1 || len(r.Connections) != 0 {
		t.Fatalf("empty page: %+v, %v", r, err)
	}
	q.Offset = 0
	if err := h.prune(t.Context(), at.AddDate(0, 0, 1), 1); err != nil {
		t.Fatal(err)
	}
	pending.discardBefore(at.AddDate(0, 0, 1).Unix())
	r, err = h.report(t.Context(), q, pending)
	if err != nil || r.Count != 0 || len(r.Connections) != 0 {
		t.Fatalf("expired connections still visible: %+v, %v", r, err)
	}
}

func TestConnectionHistory_LegacyAggregatesAndPagedConnectionScope(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traffic.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	_, initErr := db.Exec("CREATE TABLE usage ("+usageColumns+"); INSERT INTO usage VALUES(?,'local','127.0.0.1','name:tool','tool','','JP','','proxy','','',0,100)", at.Unix())
	if err := errors.Join(initErr, db.Close()); err != nil {
		t.Fatal(err)
	}
	h, err := openHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.db.Close(); err != nil {
			t.Error(err)
		}
	})
	q := protocol.TrafficQuery{From: at, To: at, Group: "connection", Sort: "download", Outbound: "proxy", Filters: map[string]string{"program": "name:tool"}, Limit: 1}
	r, err := h.report(t.Context(), q)
	if err != nil || r.Filtered.Download != 100 || r.Count != 0 {
		t.Fatalf("legacy report %+v, %v", r, err)
	}

	scope := Scope{PID: 7, Started: at, Networks: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}
	var a accounting
	b := newBatch()
	a.observe(at, scope, mihomo.Connections{}, &b)
	snap := mihomo.Connections{}
	for _, v := range []struct {
		id, source, chain string
		down              int64
	}{
		{"one", "127.0.0.1", "JP", 1}, {"two", "127.0.0.1", "JP", 2}, {"three", "10.0.0.2", "JP", 3}, {"four", "127.0.0.1", "DIRECT", 4},
	} {
		snap.Connections = append(snap.Connections, mihomo.Connection{ID: v.id, Start: at, Download: v.down, Chains: []string{v.chain}, Metadata: mihomo.ConnectionMetadata{SourceIP: v.source, Process: "tool"}})
		snap.DownloadTotal += v.down
	}
	a.observe(at.Add(time.Second), scope, snap, &b)
	for _, v := range []struct {
		includeLAN bool
		offset     int
		want       string
		count      int
		sum        int64
	}{
		{false, 0, "two", 2, 103}, {false, 1, "one", 2, 103}, {true, 0, "three", 3, 106}, {true, 1, "two", 3, 106},
	} {
		q.IncludeLAN = v.includeLAN
		q.Offset = v.offset
		r, err := h.report(t.Context(), q, b)
		if err != nil || r.Count != v.count || len(r.Connections) != 1 || r.Connections[0].Connection.ID != v.want || r.Filtered.Download != v.sum {
			t.Fatalf("LAN %t page %d: %+v, %v", v.includeLAN, v.offset, r, err)
		}
	}
}

func TestConnectionHistory_RateUsesConsecutiveSamples(t *testing.T) {
	h, err := openHistory(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.db.Close(); err != nil {
			t.Error(err)
		}
	})
	at := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name             string
		prior            bool
		elapsed          time.Duration
		core             int
		id               string
		up, down         int64
		known            bool
		upRate, downRate int64
	}{
		{"baseline", false, 0, 1, "one", 10, 20, false, 0, 0},
		{"irregular interval", true, 2500 * time.Millisecond, 1, "one", 25, 25, true, 6, 2},
		{"idle", true, time.Second, 1, "one", 10, 20, true, 0, 0},
		{"same timestamp", true, 0, 1, "one", 30, 30, false, 0, 0},
		{"counter rollback", true, time.Second, 1, "one", 9, 35, false, 0, 0},
		{"new connection", true, time.Second, 1, "two", 1, 1, false, 0, 0},
		{"restarted core", true, time.Second, 2, "one", 30, 30, false, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var a accounting
			scope := Scope{PID: 1, Started: at}
			if tc.prior {
				prior := mihomo.Connection{ID: "one", Start: at, Upload: 10, Download: 20}
				baseline := newBatch()
				a.observe(at, scope, mihomo.Connections{UploadTotal: 500, DownloadTotal: 500, Connections: []mihomo.Connection{prior}}, &baseline)
			}
			at := at.Add(tc.elapsed)
			scope.PID = tc.core
			c := mihomo.Connection{ID: tc.id, Start: scope.Started, Upload: tc.up, Download: tc.down, Metadata: mihomo.ConnectionMetadata{SourceIP: "127.0.0.1"}}
			b := newBatch()
			a.observe(at, scope, mihomo.Connections{UploadTotal: 500, DownloadTotal: 500, Connections: []mihomo.Connection{c}}, &b)
			r, err := h.report(t.Context(), protocol.TrafficQuery{Group: "connection", Outbound: "all", Sort: "total", From: at, To: at}, b)
			if err != nil || len(r.Connections) != 1 {
				t.Fatalf("report %+v, %v", r, err)
			}
			item := r.Connections[0]
			if item.RateObserved != tc.known || item.Connection.UploadSpeed != tc.upRate || item.Connection.DownloadSpeed != tc.downRate {
				t.Fatalf("known %t, up %d, down %d", item.RateObserved, item.Connection.UploadSpeed, item.Connection.DownloadSpeed)
			}
		})
	}
}

func TestConnectionHistory_NameSortUsesLatestDisplayedDestination(t *testing.T) {
	h, err := openHistory(filepath.Join(t.TempDir(), "traffic.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.db.Close(); err != nil {
			t.Error(err)
		}
	})
	at := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	scope := Scope{PID: 1, Started: at}
	var a accounting
	snap := mihomo.Connections{}
	for _, d := range []struct{ id, host, ip, port string }{
		{"b", "0.example", "10.0.0.1", "80"}, {"d", "a.example", "", "80"}, {"c", "a.example", "", "443"}, {"a", "", "2001:db8::1", "443"}, {"fallback", "", "", "22"},
	} {
		snap.Connections = append(snap.Connections, mihomo.Connection{ID: d.id, Start: at, Metadata: mihomo.ConnectionMetadata{SourceIP: "127.0.0.1", Host: d.host, DestinationIP: d.ip, DestinationPort: d.port}})
	}
	b := newBatch()
	a.observe(at, scope, snap, &b)
	snap.Connections[0].Metadata.Host = "g.example"
	a.observe(at.Add(time.Minute), scope, snap, &b)
	q := protocol.TrafficQuery{Group: "connection", Outbound: "all", Sort: "name", Ascending: true, From: at, To: at.Add(time.Minute), Limit: 2, Offset: 2}
	r, err := h.report(t.Context(), q, b)
	if err != nil || r.Count != 5 || len(r.Connections) != 2 || r.Connections[0].Connection.ID != "d" || r.Connections[1].Connection.ID != "fallback" {
		t.Fatalf("page %+v, %v", r, err)
	}
}

func TestConnectionHistory_CloseOnlyObservedAcrossContinuousSnapshots(t *testing.T) {
	at := time.Date(2026, 12, 7, 23, 59, 59, 0, time.UTC)
	end := at.Add(2 * time.Second)
	for _, tc := range []struct {
		name                          string
		restart, interrupt, regressed bool
		want                          time.Time
	}{
		{"disappeared", false, false, false, end}, {"stopped or failed snapshot", false, true, false, time.Time{}}, {"core restarted", true, false, false, time.Time{}}, {"core counters reset", false, false, true, time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, err := openHistory(filepath.Join(t.TempDir(), "traffic.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := h.db.Close(); err != nil {
					t.Error(err)
				}
			})
			var a accounting
			scope := Scope{PID: 7, Started: at}
			live := newBatch()
			c := mihomo.Connection{ID: "observed", Upload: 100, Metadata: mihomo.ConnectionMetadata{SourceIP: "127.0.0.1"}}
			a.observe(at, scope, mihomo.Connections{UploadTotal: 100, Connections: []mihomo.Connection{c}}, &live)
			if err := h.save(t.Context(), "live", live, at); err != nil {
				t.Fatal(err)
			}
			if tc.restart {
				scope.PID++
			}
			if tc.interrupt {
				a.last = time.Time{}
				a.previous = nil
			}
			total := int64(100)
			if tc.regressed {
				total = 1
			}
			closed := newBatch()
			a.observe(end, scope, mihomo.Connections{UploadTotal: total}, &closed)
			check := func(until, want time.Time, b ...batch) {
				t.Helper()
				q := protocol.TrafficQuery{Group: "connection", Outbound: "all", Sort: "total", From: at, To: until}
				r, err := h.report(t.Context(), q, b...)
				if err != nil || len(r.Connections) != 1 {
					t.Fatalf("report: %+v, %v", r, err)
				}
				item := r.Connections[0]
				if !item.Connection.ClosedAt.Equal(want) || !item.LastObserved.Equal(at) || item.Connection.Upload != 100 {
					t.Fatalf("connection %+v, want close %v", item, want)
				}
			}
			check(at, time.Time{}, closed)
			check(end, tc.want, closed)
			if err := h.save(t.Context(), "close", closed, end); err != nil {
				t.Fatal(err)
			}
			if err := h.save(t.Context(), "close", closed, end); err != nil {
				t.Fatal(err)
			}
			check(at, time.Time{})
			check(end, tc.want)
			closed.discardBefore(end.Truncate(time.Minute).Unix())
			if len(closed.Closures) != 0 {
				t.Fatal("expired preview contains closure")
			}
			if err := h.prune(t.Context(), end, 1); err != nil {
				t.Fatal(err)
			}
			var retained int
			if err := h.db.QueryRow("SELECT COUNT(*) FROM connection_closures").Scan(&retained); err != nil || retained != 0 {
				t.Fatalf("retained %d closures: %v", retained, err)
			}

		})
	}
}

func TestBridgeProgramBackfillInPreviewAndSavedHistory(t *testing.T) {
	if !platform.SupportsTrafficNamespaces {
		t.Skip("Linux namespace lookup")
	}
	at := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	scope := Scope{PID: 12, Started: at.Add(-time.Hour), Networks: []netip.Prefix{netip.MustParsePrefix("172.22.0.0/16")}}
	conn := mihomo.Connection{ID: "native", Start: at.Add(time.Second), Download: 42, Metadata: mihomo.ConnectionMetadata{Network: "tcp", SourceIP: "172.22.0.3", SourcePort: "50123", InboundIP: "172.22.0.2", InboundPort: "39387"}}
	var a accounting
	b := newBatch()
	a.observe(at, scope, mihomo.Connections{}, &b)
	a.observe(at.Add(2*time.Second), scope, mihomo.Connections{DownloadTotal: 42, Connections: []mihomo.Connection{conn}}, &b)
	work := a.identities.take(1)
	if len(work) != 1 || !work[0].Container {
		t.Fatal("missing container lookup")
	}
	h, err := openHistory(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.db.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := h.save(t.Context(), "pending", b, at); err != nil {
		t.Fatal(err)
	}
	repair := newBatch()
	path := "/usr/bin/worker"
	a.identities.finish(work, map[string]platform.TrafficProcessMatch{work[0].Key: {Container: true, Path: path, Instance: "PID 21"}}, false, &repair)
	conn.Download += 8
	a.observe(at.Add(3*time.Second), scope, mihomo.Connections{DownloadTotal: 50, Connections: []mihomo.Connection{conn}}, &repair)
	check := func(overlays ...batch) {
		t.Helper()
		q := protocol.TrafficQuery{From: at, To: at, Group: "program", Sort: "total", Outbound: "all", IncludeLAN: true}
		got, err := h.report(t.Context(), q, overlays...)
		if err != nil || len(got.Rows) != 1 || got.Rows[0].Label != path || got.Rows[0].Download != 50 {
			t.Fatalf("program report %+v, err %v", got, err)
		}
		q.Group = "connection"
		q.Filters = map[string]string{"program": "path:" + path, "process": "PID 21"}
		got, err = h.report(t.Context(), q, overlays...)
		if err != nil || len(got.Connections) != 1 || got.Connections[0].Connection.Metadata.ProcessPath != path || got.Connections[0].Download != 50 {
			t.Fatalf("connection report %+v, err %v", got, err)
		}
		q.IncludeLAN = false
		got, err = h.report(t.Context(), q, overlays...)
		if err != nil || got.Count != 1 {
			t.Fatalf("verified container missing from default report: %+v %v", got, err)
		}
	}
	check(repair)
	if err := h.save(t.Context(), "resolved", repair, at); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestContainerUsageAcrossLookupBatches(t *testing.T) {
	if !platform.SupportsTrafficNamespaces {
		t.Skip("Linux namespaces")
	}
	at := time.Unix(1800000000, 0).UTC()
	scope := Scope{PID: 8, Networks: []netip.Prefix{netip.MustParsePrefix("172.22.0.0/16")}}
	var a accounting
	b := newBatch()
	a.observe(at, scope, mihomo.Connections{}, &b)
	var snapshot mihomo.Connections
	for i := range 1000 {
		snapshot.Connections = append(snapshot.Connections, mihomo.Connection{ID: strconv.Itoa(i), Start: at.Add(time.Second), Download: 9, Upload: 3, Metadata: mihomo.ConnectionMetadata{Network: "tcp", SourceIP: "172.22.0.3", SourcePort: strconv.Itoa(40000 + i), DestinationIP: "192.0.2.2", DestinationPort: "443"}})
	}
	snapshot.DownloadTotal = 9000
	snapshot.UploadTotal = 3000
	a.observe(at.Add(2*time.Second), scope, snapshot, &b)
	for group := a.identities.take(128); len(group) > 0; group = a.identities.take(128) {
		matches := map[string]platform.TrafficProcessMatch{}
		for _, r := range group {
			matches[r.Key] = platform.TrafficProcessMatch{Instance: "PID 42", Path: "/usr/bin/curl", Container: true}
		}
		a.identities.finish(group, matches, false, &b)
	}
	h, err := openHistory(filepath.Join(t.TempDir(), "traffic.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := h.db.Close(); err != nil {
			t.Error(err)
		}
	}()
	report, err := h.report(t.Context(), protocol.TrafficQuery{From: at, To: at, Group: "program", Sort: "total", Outbound: "all"}, b)
	if err != nil || len(report.Rows) != 1 || report.Rows[0].Label != "/usr/bin/curl" || report.Rows[0].Download != 9000 || report.Rows[0].Upload != 3000 {
		t.Fatalf("verified program usage %+v, err %v", report, err)
	}
}
