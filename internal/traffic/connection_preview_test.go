package traffic

import (
	"github.com/mihari-proxy/mihari/internal/platform"
	"path/filepath"
	"testing"
	"time"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/mihomo"
)

func TestConnectionPreview_EncodesOnlyMatchingSnapshots(t *testing.T) {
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
	match := fact{Minute: at.Unix(), Dimensions: Dimensions{Kind: "local", Source: "127.0.0.1", ProgramKey: "path:/app", Node: "JP", Outbound: "proxy", Egress: "eth0", Pending: "key"}}
	node, _ := nodeIdentity(match.Dimensions)
	q := protocol.TrafficQuery{Group: "connection", Sort: "total", From: at, To: at, Outbound: "proxy",
		Filters: map[string]string{"program": match.ProgramKey, "source": match.Source, "node": node, "egress": match.Egress, "process": "pid7"}}
	for _, tc := range []struct {
		name    string
		exclude func(*fact)
	}{
		{"minute", func(f *fact) { f.Minute += 60 }},
		{"LAN", func(f *fact) { f.Kind = "lan" }},
		{"unknown source kind", func(f *fact) { f.Kind = "unknown" }},
		{"outbound", func(f *fact) { f.Outbound = "direct" }},
		{"program", func(f *fact) { f.ProgramKey = "" }},
		{"node provider", func(f *fact) { f.Provider = "other" }},
		{"source", func(f *fact) { f.Source = "127.0.0.2" }},
		{"egress", func(f *fact) { f.Egress = "" }},
		{"known process", func(f *fact) { f.Pending = ""; f.Instance = "pid9" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBatch()
			b.Connections[sampledKey{match, "match"}] = sampledConnection{last: at, connection: mihomo.Connection{ID: "match"}}
			outside := match
			tc.exclude(&outside)
			// The out-of-range year would fail JSON encoding if the preview touched this snapshot.
			b.Connections[sampledKey{outside, "excluded"}] = sampledConnection{last: at, connection: mihomo.Connection{ID: "excluded", Start: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}}
			resolution := newBatch()
			resolution.Resolved["key"] = platform.TrafficProcessMatch{Instance: "pid7"}
			got, err := h.report(t.Context(), q, b, resolution)
			if err != nil || len(got.Connections) != 1 || got.Connections[0].Connection.ID != "match" {
				t.Fatalf("connections %v, error %v", got.Connections, err)
			}
		})
	}
}
