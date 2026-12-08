package platform

import (
	"net/netip"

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
			got := matchTrafficProcesses([]TrafficProcessRequest{r}, ownerTables{tuple: tc.entries})[r.Key].Instance
			if tc.want {
				if got != "PID 210 · "+started.Format(time.RFC3339Nano) {
					t.Fatalf("identity=%q", got)
				}
			} else if got != "" {
				t.Fatalf("ambiguous identity=%q", got)
			}
		})
	}
}

func TestMatchTrafficProcesses_UDPWildcardAndConcreteOwners(t *testing.T) {
	now := time.Now()
	r := TrafficProcessRequest{Key: "test", Network: "udp", SourceIP: "127.0.0.1", SourcePort: "50000", DestIP: "192.0.2.10", DestPort: "123", Process: "browser", Start: now}
	wildcard := flowTuple{"udp", netip.MustParseAddrPort("0.0.0.0:50000"), netip.AddrPort{}}
	owner := flowOwner{12, "/test/browser", now.Add(-time.Hour)}
	tables := ownerTables{wildcard: {owner}}
	if id := matchTrafficProcesses([]TrafficProcessRequest{r}, tables)[r.Key].Instance; id == "" {
		t.Fatal("single wildcard owner missing")
	}
	specific := flowTuple{"udp", netip.MustParseAddrPort("127.0.0.1:50000"), netip.AddrPort{}}
	tables[specific] = []flowOwner{{13, "/test/browser", owner.started}}
	if id := matchTrafficProcesses([]TrafficProcessRequest{r}, tables)[r.Key].Instance; id != "" {
		t.Fatalf("multiple socket owners => %q", id)
	}
}

func TestIPv4UDPPortWithIPv6WildcardHasNoProvenOwner(t *testing.T) {
	r := TrafficProcessRequest{Key: "A", Network: "udp", SourceIP: "192.0.2.4", SourcePort: "50000", Process: "browser", Start: time.Unix(5, 0)}
	possible := flowTuple{network: "udp", local: netip.MustParseAddrPort("[::]:50000")}
	tables := ownerTables{possible: {{pid: 42, path: "/test/browser", started: time.Unix(1, 0)}}}
	if got := matchTrafficProcesses([]TrafficProcessRequest{r}, tables)[r.Key].Instance; got != "" {
		t.Fatalf("IPv6-only mode is unknown: %s", got)
	}
	tables[flowTuple{network: "udp", local: netip.MustParseAddrPort("0.0.0.0:50000")}] = []flowOwner{{pid: 43, path: "/test/browser", started: time.Unix(2, 0)}}
	if got := matchTrafficProcesses([]TrafficProcessRequest{r}, tables)[r.Key].Instance; got != "" {
		t.Fatalf("potentially dual-stack conflicting owner: %s", got)
	}
}

func TestContainerUnconnectedUDPWithoutPeerSkipsLookup(t *testing.T) {
	r := TrafficProcessRequest{Container: true, Network: "udp", SourceIP: "172.22.0.3", SourcePort: "5000"}
	if got := r.tuples(); len(got) != 0 {
		t.Fatalf("incomplete UDP request produced lookup tuples: %v", got)
	}
}
