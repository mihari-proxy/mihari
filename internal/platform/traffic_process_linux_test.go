package platform

import (
	"net/netip"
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
		return matchTrafficProcesses([]TrafficProcessRequest{req}, procTrafficSocketOwners(t.Context(), root, wanted))[req.Key].Instance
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
		if err := readFlowInodes(t.Context(), path, "udp", wanted, inodes); err != nil {
			t.Fatal(err)
		}
		flow, ok := inodes["socket:[4711]"]
		if !ok || !flow.local.Addr().IsUnspecified() || flow.local.Port() != 50123 {
			t.Fatalf("wildcard %s: %v", tc.ip, inodes)
		}
	}
}

func TestContainerProgramRequiresUniqueConnectedSocketInVisibleNamespace(t *testing.T) {
	root := t.TempDir()
	write := func(name, data string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(name, target string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
	}
	row := func(inode string) string { return "0: 030016AC:C3CB 020016AC:99DB 01 0:0 0:0 0 0 0 " + inode + "\n" }
	req := TrafficProcessRequest{Container: true, Network: "tcp", SourceIP: "172.22.0.3", SourcePort: "50123", InboundIP: "172.22.0.2", InboundPort: "39387", Start: time.Unix(103, 0)}
	lookup := func() TrafficProcessMatch {
		resolver := TrafficProcessResolver{root: root}
		resolver.Refresh(t.Context())
		return resolver.Lookup(t.Context(), []TrafficProcessRequest{req})[req.Key]
	}
	write("stat", "btime 100\nprocesses 100\n")
	link("self/ns/net", "net:[1]")
	link("10/ns/net", "net:[1]")
	write("10/net/tcp", row("80"))
	write("10/stat", "10 (host) S "+strings.Repeat("0 ", 18)+"100\n")
	link("10/exe", "/bin/host")
	link("10/fd/3", "socket:[80]")
	if m := lookup(); m.Instance != "" {
		t.Fatalf("host namespace matched: %+v", m)
	}
	link("20/ns/net", "net:[2]")
	write("20/net/fib_trie", " |-- 172.22.0.3\n /32 host LOCAL\n")
	write("20/net/tcp", row("81"))
	// A different PID in the same namespace owns the socket.
	link("21/ns/net", "net:[2]")
	write("21/stat", "21 (worker) S "+strings.Repeat("0 ", 18)+"100\n")
	link("21/exe", "/usr/bin/worker")
	link("21/fd/4", "socket:[81]")
	if m := lookup(); m.Path != "/usr/bin/worker" || m.Instance != "PID 21 · 1970-01-01T00:01:41Z" {
		t.Fatalf("container match = %+v", m)
	}
	write("20/net/tcp", row("81")+row("82"))
	if m := lookup(); m.Instance != "" {
		t.Fatalf("unclaimed inode in selected namespace: %+v", m)
	}
	write("20/net/tcp", row("81")+strings.Repeat("x", 70000))
	if m := lookup(); m.Instance != "" {
		t.Fatalf("partial table accepted: %+v", m)
	}
	write("20/net/tcp", row("81"))
	link("30/ns/net", "net:[3]")
	write("30/net/fib_trie", " |-- 172.22.0.3\n /32 host LOCAL\n")
	write("30/net/tcp", row("82"))
	if m := lookup(); m.Instance != "" {
		t.Fatalf("unresolved colliding socket matched: %+v", m)
	}
}

func TestProcBootTimeRejectsOverflow(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "stat"), []byte("btime 9223372036854775808\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := procBootTime(root); got != 0 {
		t.Fatalf("invalid boot time accepted: %d", got)
	}
}

func TestNamespaceUDPConflicts(t *testing.T) {
	r := TrafficProcessRequest{Container: true, Network: "udp", SourceIP: "172.22.0.3", SourcePort: "5000", DestIP: "192.0.2.9", DestPort: "53", Start: time.Unix(100, 0)}
	connected := r.tuples()[0]
	owner := flowOwner{1, "/curl", time.Unix(80, 0)}
	wildcard := flowTuple{"udp", netip.MustParseAddrPort("0.0.0.0:5000"), netip.AddrPort{}}
	if _, ok := matchTrafficProcess(r, ownerTables{connected: {owner}, wildcard: {{2, "/dns", owner.started}}}); ok {
		t.Fatal("competing wildcard socket was ignored")
	}
	if _, ok := matchTrafficProcess(r, ownerTables{wildcard: {owner}}); ok {
		t.Fatal("wildcard alone was accepted")
	}
}
