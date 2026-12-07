package platform

import (
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestMatchTrafficProcesses_IdentityEvidence(t *testing.T) {
	started := time.Date(2026, 12, 6, 14, 30, 0, 0, time.UTC)
	tuple := flowTuple{"tcp", netip.MustParseAddrPort("127.0.0.1:50123"), netip.MustParseAddrPort("127.0.0.1:7890")}
	r := TrafficProcessRequest{Key: "socket", Network: "tcp", SourceIP: "127.0.0.1", SourcePort: "50123", InboundIP: "127.0.0.1", InboundPort: "7890", DestIP: "192.0.2.1", DestPort: "443", ProcessPath: "/test/browser", Start: started.Add(time.Second)}
	for _, tc := range []struct {
		name    string
		entries []flowOwner
		want    bool
	}{
		{"verified", []flowOwner{{210, "/test/browser", started}}, true},
		{"process started after sample", []flowOwner{{210, "/test/browser", started.Add(time.Minute)}}, false},
		{"different executable", []flowOwner{{210, "/other/browser", started}}, false},
		{"ambiguous socket", []flowOwner{{210, "/test/browser", started}, {220, "/test/browser", started}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := matchTrafficProcesses([]TrafficProcessRequest{r}, ownerTables{tuple: tc.entries})[r.Key]
			if tc.want {
				if !strings.Contains(got, "210") || !strings.Contains(got, started.Format(time.RFC3339)) {
					t.Fatalf("identity=%q", got)
				}
			} else if got != "" {
				t.Fatalf("ambiguous identity=%q", got)
			}
		})
	}
}
