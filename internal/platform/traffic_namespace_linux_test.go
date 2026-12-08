package platform

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestNamespaceLookupAcrossBatches(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "42")
	for _, p := range []string{"self/ns", "42/ns", "42/fd", "42/net", "99/ns", "99/fd"} {
		if err := os.MkdirAll(filepath.Join(root, p), 0700); err != nil {
			t.Fatal(err)
		}
	}
	link := func(name, target string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("stat", "btime 100\nprocesses 100\n")
	link("self/ns/net", "net:[1]")
	link("42/ns/net", "net:[2]")
	link("99/ns/net", "net:[1]")
	link("42/exe", "/usr/bin/curl")
	write("42/net/fib_trie", " |-- 172.22.0.3\n /32 host LOCAL\n")
	write("42/stat", "42 (curl) S "+strings.Repeat("0 ", 18)+"100\n")
	procLists, fdLists := 0, 0
	resolver := TrafficProcessResolver{root: root, roster: func(ctx context.Context, path string) (map[procDirectory]bool, error) {
		procLists++
		return procDirectories(ctx, path)
	}, list: func(path string) ([]os.DirEntry, error) {
		switch path {
		case filepath.Join(dir, "fd"):
			fdLists++
		default:
			t.Fatalf("unrelated process scan: %s", path)
		}
		return os.ReadDir(path)
	}}
	if resolver.Refresh(t.Context()) != 1 || procLists != 1 {
		t.Fatal("cold index was not published")
	}
	var reqs []TrafficProcessRequest
	var rows strings.Builder
	for i := 0; i < 1000; i++ {
		port := 40000 + i
		fmt.Fprintf(&rows, "0: 030016AC:%04X 020016AC:01BB 01 0:0 0:0 0 0 0 %d\n", port, 1000+i)
		link("42/fd/"+strconv.Itoa(i+3), fmt.Sprintf("socket:[%d]", 1000+i))
		reqs = append(reqs, TrafficProcessRequest{Key: strconv.Itoa(i), Container: true, Network: "tcp", SourceIP: "172.22.0.3", SourcePort: strconv.Itoa(port), DestIP: "172.22.0.2", DestPort: "443", Start: time.Unix(103, 0)})
	}
	write("42/net/tcp", rows.String())
	for start := 0; start < len(reqs); start += 128 {
		group := reqs[start:min(start+128, len(reqs))]
		results := resolver.Lookup(t.Context(), group)
		for _, r := range group {
			if m := results[r.Key]; !m.Container || m.Path != "/usr/bin/curl" || m.Instance != "PID 42 · 1970-01-01T00:01:41Z" {
				t.Fatalf("missing attribution for %s: %+v", r.Key, m)
			}
		}
	}
	if procLists != 1 || fdLists != 8 {
		t.Fatalf("cold+warm proc enumerations=%d, candidate fd directory enumerations=%d", procLists, fdLists)
	}

	first := reqs[0]
	tooEarly := first
	tooEarly.Start = time.Unix(101, 500_000_000)
	if got := resolver.Lookup(t.Context(), []TrafficProcessRequest{tooEarly}); len(got) != 0 {
		t.Fatal("uncertain process start accepted")
	}

	tun := first
	tun.TUN = true
	tun.SourceIP = "198.18.0.1"
	tun.SourcePort = "63000"
	observed := tun.tuples()[0]
	queries := 0
	resolver.original = func(_ context.Context, tuple flowTuple) (flowTuple, bool) {
		queries++
		if tuple != observed {
			t.Fatalf("inexact conntrack query %+v", tuple)
		}
		return first.tuples()[0], true
	}
	missingStart := tun
	missingStart.Start = time.Time{}
	if got := resolver.Lookup(t.Context(), []TrafficProcessRequest{missingStart}); len(got) != 0 || queries != 0 {
		t.Fatal("missing timestamp triggered tuple recovery")
	}
	if got := resolver.Lookup(t.Context(), []TrafficProcessRequest{tun})[tun.Key]; got.Path != "/usr/bin/curl" || queries != 1 {
		t.Fatalf("translated match %+v, queries=%d", got, queries)
	}
	resolver.original = func(context.Context, flowTuple) (flowTuple, bool) { queries++; return flowTuple{}, false }
	if got := resolver.Lookup(t.Context(), []TrafficProcessRequest{tun}); len(got) != 0 || queries != 2 {
		t.Fatal("unavailable mapping yielded an owner")
	}
	tun.DestIP = ""
	if got := resolver.Lookup(t.Context(), []TrafficProcessRequest{tun}); len(got) != 0 || queries != 2 {
		t.Fatal("incomplete tuple triggered conntrack")
	}
	// PID 43 inherited the matching socket after the roster was published.
	if err := os.MkdirAll(filepath.Join(root, "43/ns"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "43/fd"), 0700); err != nil {
		t.Fatal(err)
	}
	link("43/ns/net", "net:[2]")
	link("43/fd/3", "socket:[1000]")
	write("stat", "btime 100\nprocesses 101\n")
	if got := resolver.Lookup(t.Context(), reqs[:1]); len(got) != 0 || procLists != 1 {
		t.Fatal("new holder bypassed roster validation or forced rediscovery")
	}
	// A fresh resolver sees both holders. The second PID is deliberately
	// unreadable as an owner, so it must also prevent a positive match.
	fresh := TrafficProcessResolver{root: root}
	fresh.Refresh(t.Context())
	if got := fresh.Lookup(t.Context(), reqs[:1]); len(got) != 0 {
		t.Fatal("inherited descriptor produced a unique owner")
	}
	if err := os.Remove(filepath.Join(root, "43/fd/3")); err != nil {
		t.Fatal(err)
	}
	if m := fresh.Lookup(t.Context(), reqs[:1])[first.Key]; m.Path != "/usr/bin/curl" {
		t.Fatal("unique owner lost after scheduled refresh")
	}
	write("42/stat", "42 (new) S "+strings.Repeat("0 ", 18)+"500\n")
	if got := fresh.Lookup(t.Context(), reqs[:1]); len(got) != 0 {
		t.Fatal("reused pid accepted")
	}
}

func TestConntrackReplyMustCorrelateBothDirections(t *testing.T) {
	for _, ips := range [][3]string{{"198.18.0.1", "172.22.0.3", "192.0.2.5"}, {"fd00::1", "fd00:1::3", "2001:db8::5"}} {
		ap := func(ip string, p uint16) netip.AddrPort { return netip.AddrPortFrom(netip.MustParseAddr(ip), p) }
		post := flowTuple{"tcp", ap(ips[0], 62000), ap(ips[2], 443)}
		pre := flowTuple{"tcp", ap(ips[1], 51000), post.peer}
		attrs := append(ctAttr(ctOriginal, ctTuple(pre)), ctAttr(ctReply, ctTuple(reverseTuple(post)))...)
		if got, ok := parseConntrack(attrs, post); !ok || got != pre {
			t.Fatalf("original=%v ok=%t", got, ok)
		}
		for _, bad := range [][]byte{attrs[:len(attrs)-1], append(ctAttr(ctOriginal, ctTuple(pre)), ctAttr(ctReply, ctTuple(post))...), append(attrs, ctAttr(ctReply, ctTuple(reverseTuple(post)))...)} {
			if _, ok := parseConntrack(bad, post); ok {
				t.Fatal("accepted malformed or unrelated mapping")
			}
		}
	}
}

func TestNamespaceRefreshCatchesUpWithUnrelatedBirths(t *testing.T) {
	root := t.TempDir()
	mkdir := func(name string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(name, target string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	mkdir("self/ns")
	link("self/ns/net", "net:[1]")
	for i := 1; i <= 600; i++ {
		mkdir(fmt.Sprintf("%d/ns", i))
		if i != 42 {
			link(fmt.Sprintf("%d/ns/net", i), "net:[1]")
		}
	}
	link("42/ns/net", "net:[2]")
	mkdir("42/net")
	mkdir("42/fd")
	write("42/net/fib_trie", " |-- 172.22.0.3\n /32 host LOCAL\n")
	write("42/net/tcp", "0: 030016AC:C3CB 020016AC:01BB 01 0:0 0:0 0 0 0 1000\n")
	write("42/stat", "42 (curl) S "+strings.Repeat("0 ", 18)+"100\n")
	link("42/exe", "/usr/bin/curl")
	link("42/fd/4", "socket:[1000]")
	resolver := TrafficProcessResolver{root: root}
	var gen uint64
	for i := 0; i < 4 && gen == 0; i++ {
		mkdir(fmt.Sprintf("%d/ns", 800+i))
		link(fmt.Sprintf("%d/ns/net", 800+i), "net:[1]")
		write("stat", fmt.Sprintf("btime 100\nprocesses %d\n", 601+i))
		gen = resolver.Refresh(t.Context())
	}
	req := TrafficProcessRequest{Key: "curl", Container: true, Network: "tcp", SourceIP: "172.22.0.3", SourcePort: "50123", DestIP: "172.22.0.2", DestPort: "443", Start: time.Unix(110, 0)}
	if gen == 0 || resolver.Lookup(t.Context(), []TrafficProcessRequest{req})[req.Key].Path != "/usr/bin/curl" {
		t.Fatal("unrelated process creation starved attribution")
	}
}

func TestProcTaskBirthsAfterLongInterruptLine(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "stat"), []byte("intr "+strings.Repeat("0 ", 40000)+"\nprocesses 984\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if count, ok := procTaskBirths(root); !ok || count != 984 {
		t.Fatalf("counter=%d ok=%t", count, ok)
	}
}
