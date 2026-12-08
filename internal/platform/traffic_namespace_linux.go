package platform

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

const namespaceRefreshInterval = 30 * time.Second

type trafficNamespace struct {
	id   string
	pids []string
}
type namespaceSnapshot struct {
	byAddress   map[netip.Addr][]*trafficNamespace
	boot        int64
	generation  uint64
	births      uint64
	startMargin time.Duration
}
type namespaceDiscovery struct {
	snapshot *namespaceSnapshot
	host     string
	entries  []os.DirEntry
	spaces   map[string]*trafficNamespace
}

// TrafficProcessResolver indexes visible network namespaces for one Stats collector.
// The sample worker advances discovery; the lookup worker reads published snapshots.
type TrafficProcessResolver struct {
	root      string
	list      func(string) ([]os.DirEntry, error)
	original  func(context.Context, flowTuple) (flowTuple, bool)
	published atomic.Pointer[namespaceSnapshot]
	build     *namespaceDiscovery
	next      time.Time
}

func (p *TrafficProcessResolver) procRoot() string {
	if p.root != "" {
		return p.root
	}
	return "/proc"
}
func (p *TrafficProcessResolver) entries(dir string) ([]os.DirEntry, error) {
	if p.list != nil {
		return p.list(dir)
	}
	return os.ReadDir(dir)
}

// Refresh advances discovery by at most 256 directory entries per sample. The
// lookup path never starts discovery, even on a batch consisting only of misses.
func (p *TrafficProcessResolver) Refresh(ctx context.Context) uint64 {
	current := p.published.Load()
	var generation uint64
	if current != nil {
		generation = current.generation
	}
	if ctx.Err() != nil || time.Now().Before(p.next) {
		return generation
	}
	root := p.procRoot()
	if p.build == nil {
		p.next = time.Now().Add(namespaceRefreshInterval)
		births, ok := procTaskBirths(root)
		if !ok {
			return generation
		}
		entries, err := p.entries(root)
		if err != nil {
			return generation
		}
		host, err := os.Readlink(filepath.Join(root, "self/ns/net"))
		if err != nil {
			return generation
		}
		boot := procBootTime(root)
		if boot <= 0 {
			return generation
		}
		p.build = &namespaceDiscovery{snapshot: &namespaceSnapshot{byAddress: map[netip.Addr][]*trafficNamespace{}, boot: boot, generation: generation + 1, births: births, startMargin: procStartMargin(boot)}, host: host, entries: entries, spaces: map[string]*trafficNamespace{}}
		p.next = time.Time{}
	}
	b := p.build
	for range min(256, len(b.entries)) {
		if ctx.Err() != nil {
			return generation
		}
		e := b.entries[0]
		b.entries = b.entries[1:]
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		dir := filepath.Join(root, e.Name())
		ns, err := os.Readlink(filepath.Join(dir, "ns/net"))
		if err != nil || ns == b.host {
			continue
		}
		space := b.spaces[ns]
		if space == nil {
			ips := namespaceAddresses(ctx, dir)
			if ctx.Err() != nil {
				p.build = nil
				return generation
			}
			if len(ips) == 0 {
				continue
			}
			space = &trafficNamespace{id: ns}
			b.spaces[ns] = space
			for ip := range ips {
				b.snapshot.byAddress[ip] = append(b.snapshot.byAddress[ip], space)
			}
		}
		space.pids = append(space.pids, e.Name())
	}
	if ctx.Err() != nil {
		p.build = nil
		return generation
	}
	if len(b.entries) > 0 {
		return generation
	}
	p.published.Store(b.snapshot)
	p.build = nil
	p.next = time.Now().Add(namespaceRefreshInterval)
	return b.snapshot.generation
}

// btime truncates the boot epoch to seconds. Reading boottime before wall
// time gives an upper bound on the missing fraction; stat starttime adds
// at most one USER_HZ tick. Keep the reported instance key stable.
func procStartMargin(boot int64) time.Duration {
	const tick = 10 * time.Millisecond
	var elapsed unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &elapsed); err == nil {
		upper := time.Now().Add(-time.Duration(elapsed.Nano())).Sub(time.Unix(boot, 0))
		if upper >= 0 && upper < time.Second {
			return upper + tick
		}
	}
	return time.Second + tick
}

// Linux counts all task births monotonically. A changed counter invalidates
// completeness of the cached roster, even if an exit kept the PID count equal.
// A miss waits for the next independently scheduled discovery pass.
func procTaskBirths(root string) (uint64, bool) {
	f, err := os.Open(filepath.Join(root, "stat"))
	if err != nil {
		return 0, false
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		if v, ok := strings.CutPrefix(scan.Text(), "processes "); ok {
			n, err := strconv.ParseUint(v, 10, 64)
			return n, err == nil
		}
	}
	return 0, false
}

func namespaceAddresses(ctx context.Context, dir string) map[netip.Addr]bool {
	ips := map[netip.Addr]bool{}
	// fib_trie leaf addresses followed by /32 host LOCAL are assigned IPv4
	// addresses. Route prefixes and broadcast leaves cannot establish ownership.
	if f, err := os.Open(filepath.Join(dir, "net/fib_trie")); err == nil {
		defer f.Close()
		scan := bufio.NewScanner(f)
		var leaf netip.Addr
		for scan.Scan() {
			if ctx.Err() != nil {
				return nil
			}
			line := strings.TrimSpace(scan.Text())
			if line == "/32 host LOCAL" && leaf.IsValid() && !leaf.IsLoopback() {
				ips[leaf] = true
			}
			leaf = netip.Addr{}
			if addr, ok := strings.CutPrefix(line, "|-- "); ok {
				leaf, _ = netip.ParseAddr(addr)
			}
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	if f, err := os.Open(filepath.Join(dir, "net/if_inet6")); err == nil {
		defer f.Close()
		scan := bufio.NewScanner(f)
		for scan.Scan() {
			if ctx.Err() != nil {
				return nil
			}
			fields := strings.Fields(scan.Text())
			if len(fields) == 0 {
				continue
			}
			raw, err := hex.DecodeString(fields[0])
			ip, ok := netip.AddrFromSlice(raw)
			if err == nil && ok && ip.Is6() && !ip.IsLoopback() {
				ips[ip] = true
			}
		}
	}
	return ips
}

func (p *TrafficProcessResolver) lookupContainers(ctx context.Context, requests []TrafficProcessRequest, out map[string]TrafficProcessMatch) {
	idx := p.published.Load()
	if idx == nil || len(idx.byAddress) == 0 {
		return
	}
	if births, ok := procTaskBirths(p.procRoot()); !ok || births != idx.births {
		return
	}
	groups := map[*trafficNamespace][]TrafficProcessRequest{}
	lookupOriginal := p.original
	if lookupOriginal == nil {
		lookupOriginal = conntrackOriginal
	}
	for _, r := range requests {
		if ctx.Err() != nil {
			return
		}
		src := flowAddress(r.SourceIP, r.SourcePort)
		spaces := idx.byAddress[src.Addr()]
		if len(spaces) == 0 && r.TUN && r.Process == "" && r.ProcessPath == "" {
			dst := flowAddress(r.DestIP, r.DestPort)
			if !src.IsValid() || !dst.IsValid() || src.Addr().BitLen() != dst.Addr().BitLen() {
				continue
			}
			original, ok := lookupOriginal(ctx, flowTuple{strings.ToLower(r.Network), src, dst})
			if !ok {
				continue
			}
			r.SourceIP, r.SourcePort = original.local.Addr().String(), strconv.Itoa(int(original.local.Port()))
			r.DestIP, r.DestPort = original.peer.Addr().String(), strconv.Itoa(int(original.peer.Port()))
			r.InboundIP, r.InboundPort = "", ""
			spaces = idx.byAddress[original.local.Addr()]
		}
		if len(spaces) == 1 {
			r.Start = r.Start.Add(-idx.startMargin)
			groups[spaces[0]] = append(groups[spaces[0]], r)
		}
	}
	confirmed := map[string]TrafficProcessMatch{}
	for ns, group := range groups {
		matches := lookupTrafficGroup(ctx, group, func(ctx context.Context, wanted map[flowTuple]bool) ownerTables {
			return p.namespaceOwners(ctx, ns, idx.boot, wanted)
		})
		for key, m := range matches {
			confirmed[key] = m
		}
	}
	if births, ok := procTaskBirths(p.procRoot()); ok && births == idx.births && ctx.Err() == nil {
		maps.Copy(out, confirmed)
	}
}

// Only indexed members of a matching namespace are inspected. Namespace and
// descriptor links are live evidence; an indexed PID alone is never an owner.
func (p *TrafficProcessResolver) namespaceOwners(ctx context.Context, ns *trafficNamespace, boot int64, wanted map[flowTuple]bool) ownerTables {
	root := p.procRoot()
	inodes := map[string]flowTuple{}
	for name, network := range procFlowTables(wanted) {
		var lastErr error
		complete := false
		for _, pid := range ns.pids {
			if ctx.Err() != nil {
				return nil
			}
			dir := filepath.Join(root, pid)
			if id, _ := os.Readlink(filepath.Join(dir, "ns/net")); id != ns.id {
				continue
			}
			err := readFlowInodes(ctx, filepath.Join(dir, "net", name), network, wanted, inodes)
			if id, _ := os.Readlink(filepath.Join(dir, "ns/net")); id != ns.id {
				return nil
			}
			if err == nil {
				complete = true
				break
			}
			if lastErr == nil || !errors.Is(err, os.ErrNotExist) {
				lastErr = err
			}
		}
		if !complete && !(strings.HasSuffix(name, "6") && errors.Is(lastErr, os.ErrNotExist)) {
			return nil
		}
	}
	if len(inodes) == 0 {
		return nil
	}
	owners := ownerTables{}
	found := map[string]bool{}
	for _, pidName := range ns.pids {
		if ctx.Err() != nil {
			return nil
		}
		dir := filepath.Join(root, pidName)
		if id, _ := os.Readlink(filepath.Join(dir, "ns/net")); id != ns.id {
			continue
		}
		fds, err := p.entries(filepath.Join(dir, "fd"))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil
		}
		var owner flowOwner
		for _, fd := range fds {
			if ctx.Err() != nil {
				return nil
			}
			path := filepath.Join(dir, "fd", fd.Name())
			inode, err := os.Readlink(path)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				return nil
			}
			tuple, ok := inodes[inode]
			if !ok {
				continue
			}
			if owner.pid == 0 {
				pid, _ := strconv.Atoi(pidName)
				owner = procFlowOwner(dir, pid, boot)
			}
			if check, _ := os.Readlink(path); check != inode {
				return nil
			}
			found[inode] = true
			owners[tuple] = append(owners[tuple], owner)
		}
		if owner.pid != 0 {
			if id, _ := os.Readlink(filepath.Join(dir, "ns/net")); id != ns.id {
				return nil
			}
		}
	}
	for inode, tuple := range inodes {
		if !found[inode] {
			owners[tuple] = append(owners[tuple], flowOwner{})
		}
	}
	return owners
}
