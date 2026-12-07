package traffic

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
)

func TestHistory_SearchMatchesRankedCellsBeforePagination(t *testing.T) {
	h, err := openHistory(filepath.Join(t.TempDir(), "traffic.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.db.Close(); err != nil {
			t.Error(err)
		}
	})
	at := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	pending := newBatch()
	for _, row := range []struct {
		kind, label string
		up, down    int64
	}{
		{"local", "/a/editor", 4, 4},
		{"local", "/b/ÉTOILE_100%", 1024, 2048},
		{"local", "/c/ÉTOILE 100", 1, 2},
		{"unknown", "", 3, 5},
	} {
		d := Dimensions{Kind: row.kind, Program: row.label, ProgramKey: "key:" + row.label, Outbound: "proxy"}
		pending.Facts[fact{Minute: at.Unix(), Dimensions: d}] = protocol.TrafficBytes{Upload: row.up, Download: row.down}
	}
	pending.Core[at.Unix()] = bucket{TrafficBytes: protocol.TrafficBytes{Upload: 2048, Download: 4096}}
	q := protocol.TrafficQuery{From: at, To: at, Outbound: "proxy", Group: "program", Sort: "name", Ascending: true, Limit: 1}
	base, err := h.report(t.Context(), q, pending)
	if err != nil || base.Count != 3 || len(base.Rows) != 1 || base.Rows[0].Label != "/a/editor" {
		t.Fatalf("baseline %+v: %v", base, err)
	}
	for _, c := range []struct {
		search        string
		offset, count int
		want          string
	}{
		{"  éToIlE  ", 1, 2, "/c/ÉTOILE 100"},
		{"_100%", 0, 1, "/b/ÉTOILE_100%"},
		{"1.0 kIB", 0, 1, "/b/ÉTOILE_100%"},
		{"2.0 KiB", 0, 1, "/b/ÉTOILE_100%"},
		{"3.0 KiB", 0, 1, "/b/ÉTOILE_100%"},
		{"ÉTOILE", 2, 2, ""},
		{"   ", 2, 3, "/c/ÉTOILE 100"},
		{"key:", 0, 0, ""},
	} {
		t.Run(c.search, func(t *testing.T) {
			q.Search, q.Offset = c.search, c.offset
			r, err := h.report(t.Context(), q, pending)
			if err != nil {
				t.Fatal(err)
			}
			var labels []string
			for _, row := range r.Rows {
				labels = append(labels, row.Label)
			}
			var want []string
			if c.want != "" {
				want = []string{c.want}
			}
			if r.Count != c.count || !slices.Equal(labels, want) {
				t.Fatalf("count %d, labels %q; want %d, %q", r.Count, labels, c.count, want)
			}
			if r.Core != base.Core || r.Filtered != base.Filtered || r.UnknownSource != base.UnknownSource || !slices.Equal(r.Trend, base.Trend) {
				t.Fatalf("search changed summary: %+v", r)
			}
		})
	}
}
