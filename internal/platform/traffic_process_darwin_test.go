package platform

import (
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestDarwinTrafficProcessMatch_FieldRecords(t *testing.T) {
	req := TrafficProcessRequest{Key: "a", Network: "tcp", SourceIP: "::1", SourcePort: "50123", InboundIP: "::1", InboundPort: "7890", Start: time.Unix(10, 0), Process: "App"}
	wanted := map[flowTuple]bool{req.tuples()[0]: true}
	input := "p123\x00\nf3\x00PTCP\x00n[::1]:50123->[::1]:7890\x00\nf4\x00PTCP\x00n[::1]:50123->[::1]:7891\x00\n"
	result, err := readDarwinFlowOwners(strings.NewReader(input), wanted, func(pid int) flowOwner { return flowOwner{pid, "/opt/App", time.Unix(5, 0)} })
	if err != nil {
		t.Fatal(err)
	}
	extra := req
	extra.InboundPort = "7891"
	if _, ok := result[extra.tuples()[0]]; ok {
		t.Fatal("unrequested destination port was retained")
	}
	if got := matchTrafficProcesses([]TrafficProcessRequest{req}, result)[req.Key].Instance; got != "PID 123 · 1970-01-01T00:00:05Z" {
		t.Fatalf("owner = %q", got)
	}
}

func TestDarwinFlowOwners_WildcardRequiresLsofAddressFamily(t *testing.T) {
	v4 := flowTuple{network: "udp", local: netip.MustParseAddrPort("0.0.0.0:50000")}
	v6 := flowTuple{network: "udp", local: netip.MustParseAddrPort("[::]:50000")}
	wanted := map[flowTuple]bool{v4: true, v6: true}
	input := "p12\x00\nf3\x00tIPv4\x00PUDP\x00n*:50000\x00\np13\x00\nf3\x00tIPv6\x00PUDP\x00n*:50000\x00\np14\x00\nf3\x00PUDP\x00n*:50000\x00\n"
	got, err := readDarwinFlowOwners(strings.NewReader(input), wanted, func(pid int) flowOwner { return flowOwner{pid, "/test/App", time.Unix(5, 0)} })
	if err != nil {
		t.Fatal(err)
	}
	if len(got[v4]) != 1 || got[v4][0].pid != 12 || len(got[v6]) != 1 || got[v6][0].pid != 13 {
		t.Fatalf("wildcard row families: %v", got)
	}
}
