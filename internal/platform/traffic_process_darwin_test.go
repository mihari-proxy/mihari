package platform

import (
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
	if got := matchTrafficProcesses([]TrafficProcessRequest{req}, result)[req.Key]; got != "PID 123 · 1970-01-01T00:00:05Z" {
		t.Fatalf("owner = %q", got)
	}
}
