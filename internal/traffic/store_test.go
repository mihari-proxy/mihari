package traffic

import (
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/platform"
	"path/filepath"
	"testing"
	"time"
)

func TestHistory_RepairInstanceOnceAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traffic.db")
	h, err := openHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	b := newBatch()
	b.Seen = now
	k := fact{Minute: now.Unix(), Dimensions: Dimensions{Kind: "local", Program: "Firefox", ProgramKey: "name:Firefox", Pending: "conn", Outbound: "proxy", Node: "JP"}}
	b.Facts[k] = protocol.TrafficBytes{Download: 20}
	b.Core[k.Minute] = bucket{TrafficBytes: protocol.TrafficBytes{Download: 30}}
	if err = h.save(t.Context(), "one", b, now); err != nil {
		t.Fatal(err)
	}
	if err = h.save(t.Context(), "one", b, now); err != nil {
		t.Fatal(err)
	}
	repair := newBatch()
	repair.Resolved["conn"] = platform.TrafficProcessMatch{Instance: "PID 702"}
	repair.Seen = now
	if err = h.save(t.Context(), "two", repair, now); err != nil {
		t.Fatal(err)
	}
	if err = h.db.Close(); err != nil {
		t.Fatal(err)
	}
	h, err = openHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.db.Close(); err != nil {
			t.Error(err)
		}
	})
	q := protocol.TrafficQuery{From: now, To: now, Group: "process", Sort: "total", Outbound: "proxy"}
	r, err := h.report(t.Context(), q, newBatch())
	if err != nil {
		t.Fatal(err)
	}
	if r.Core.Download != 30 || r.Filtered.Download != 20 || len(r.Rows) != 1 || r.Rows[0].Label != "PID 702" || r.Rows[0].Download != 20 || len(r.Trend) != 1 || r.Trend[0].Download != 20 {
		t.Fatalf("report %+v", r)
	}
}
