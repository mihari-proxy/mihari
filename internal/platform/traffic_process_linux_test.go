package platform

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestProcTrafficProcessMatch_FromSyntheticTables(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"net", "12/fd", "13/fd"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	put := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(name, dest string) {
		t.Helper()
		if err := os.Symlink(dest, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	boot := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	put("stat", "btime "+strconv.FormatInt(boot.Unix(), 10)+"\n")
	put("net/tcp", "sl local_address rem_address st\n0: 0100007F:C3CB 0100007F:1ED2 01 0:0 0:0 0 0 0 4711\n") // 50123 -> 7890
	put("12/stat", "12 (test ) (worker)) S "+strings.Repeat("0 ", 18)+"150\n")
	link("12/fd/3", "socket:[4711]")
	link("12/exe", "/test/browser")
	req := TrafficProcessRequest{Key: "a", Network: "tcp", SourceIP: "127.0.0.1", SourcePort: "50123", InboundIP: "127.0.0.1", InboundPort: "7890", Process: "browser", Start: boot.Add(2 * time.Second)}
	wanted := map[flowTuple]bool{req.tuples()[0]: true}
	lookup := func() string {
		t.Helper()
		return matchTrafficProcesses([]TrafficProcessRequest{req}, procTrafficSocketOwners(t.Context(), root, wanted))[req.Key]
	}
	if got := lookup(); got != "PID 12 · 2026-01-01T00:00:01.5Z" {
		t.Fatalf("owner = %q", got)
	}
	// A second process inherited the socket. Even a matching old process and tuple are now ambiguous.
	put("13/stat", "13 (browser) S "+strings.Repeat("0 ", 18)+"150\n")
	link("13/fd/4", "socket:[4711]")
	link("13/exe", "/test/browser")
	if got := lookup(); got != "" {
		t.Fatalf("shared socket owner = %q", got)
	}
}

func TestProcTrafficUDPWildcardTables(t *testing.T) {
	for _, tc := range []struct{ ip, procIP string }{{"127.0.0.1", "00000000"}, {"::1", "00000000000000000000000000000000"}} {
		req := TrafficProcessRequest{Key: "udp", Network: "udp", SourceIP: tc.ip, SourcePort: "50123", Process: "browser", Start: time.Now()}
		path := filepath.Join(t.TempDir(), "udp")
		line := "1: " + tc.procIP + ":C3CB " + tc.procIP + ":0000 07 0:0 0:0 0 0 0 4711\n"
		if err := os.WriteFile(path, []byte(line), 0600); err != nil {
			t.Fatal(err)
		}
		wanted := map[flowTuple]bool{}
		for _, k := range req.tuples() {
			wanted[k] = true
		}
		inodes := map[string]flowTuple{}
		readFlowInodes(t.Context(), path, "udp", wanted, inodes)
		flow, ok := inodes["socket:[4711]"]
		if !ok || !flow.local.Addr().IsUnspecified() || flow.local.Port() != 50123 {
			t.Fatalf("wildcard %s: %v", tc.ip, inodes)
		}
	}
}
