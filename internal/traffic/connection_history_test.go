package traffic

import (
	"database/sql"
	"errors"
	"net/netip"
	"path/filepath"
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
	pending.Resolved[connectionKey(scope, c.ID)] = "pid7"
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
