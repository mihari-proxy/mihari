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
)

const namespaceRefreshInterval = 30 * time.Second

type trafficNamespace struct {
	id   string
	pids []string
}
type namespaceSnapshot struct {
	byAddress  map[netip.Addr][]*trafficNamespace
	boot       int64
	generation uint64
	births     uint64
}
type namespaceDiscovery struct {
	unpublished bool
	host        string
	boot        int64
	births      uint64
	known       map[procDirectory]string
	addresses   map[string]map[netip.Addr]bool
	pending     []procDirectory
}

// TrafficProcessResolver indexes visible network namespaces for one Stats collector.
// The sample worker advances discovery; the lookup worker reads published snapshots.
type TrafficProcessResolver struct {
	root        string
	list        func(string) ([]os.DirEntry, error)
	roster      func(context.Context, string) (map[procDirectory]bool, error)
	fullRefresh time.Time
	original    func(context.Context, flowTuple) (flowTuple, bool)
	published   atomic.Pointer[namespaceSnapshot]
	build       *namespaceDiscovery
	next        time.Time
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

// Refresh is driven by samples, independently of lookups. A census reads the
// PID directory once. Only new directory identities need namespace inspection.
func (p *TrafficProcessResolver) Refresh(ctx context.Context) uint64 {
	var generation uint64
	if current := p.published.Load(); current != nil {
		generation = current.generation
	}
	now := time.Now()
	if ctx.Err() != nil || now.Before(p.next) {
		return generation
	}
	root := p.procRoot()
	p.next = now.Add(5 * time.Second)
	births, ok := procTaskBirths(root)
	if !ok {
		return generation
	}
	b := p.build
	full := b == nil || (!b.unpublished && !now.Before(p.fullRefresh))
	if full {
		host, err := os.Readlink(filepath.Join(root, "self/ns/net"))
		if err != nil {
			return generation
		}
		boot := procBootTime(root)
		if boot <= 0 {
			return generation
		}
		b = &namespaceDiscovery{host: host, boot: boot, known: map[procDirectory]string{}, addresses: map[string]map[netip.Addr]bool{}}
	}
	if full || b.births != births {
		read := p.roster
		if read == nil {
			read = procDirectories
		}
		dirs, err := read(ctx, root)
		if err != nil {
			return generation
		}
		b.reconcile(dirs)
		b.unpublished = true
		b.births = births
		p.build = b
		if full {
			p.fullRefresh = time.Time{}
		}
	} else if !b.unpublished {
		return generation
	}
	for range min(256, len(b.pending)) {
		if ctx.Err() != nil {
			return generation
		}
		pid := b.pending[0]
		dir := filepath.Join(root, pid.name)
		ns, err := os.Readlink(filepath.Join(dir, "ns/net"))
		if err != nil || ns == b.host {
			ns = ""
		} else if _, ok := b.addresses[ns]; !ok {
			ips := namespaceAddresses(ctx, dir)
			if ctx.Err() != nil {
				return generation
			}
			if len(ips) > 0 {
				b.addresses[ns] = ips
			}
		}
		b.known[pid] = ns
		b.pending = b.pending[1:]
	}
	if len(b.pending) > 0 {
		p.next = time.Time{}
		return generation
	}
	if ctx.Err() != nil {
		return generation
	}
	// A birth during the pass is reconciled on the next sample, without
	// discarding work or waiting for the full refresh interval.
	if end, ok := procTaskBirths(root); !ok || end != births {
		p.next = time.Time{}
		return generation
	}
	p.published.Store(b.snapshot(generation + 1))
	b.unpublished = false
	if p.fullRefresh.IsZero() {
		p.fullRefresh = now.Add(namespaceRefreshInterval)
	}
	return generation + 1
}

func (b *namespaceDiscovery) reconcile(live map[procDirectory]bool) {
	for pid := range b.known {
		if !live[pid] {
			delete(b.known, pid)
		}
	}
	b.pending = b.pending[:0]
	for pid := range live {
		if _, ok := b.known[pid]; !ok {
			b.pending = append(b.pending, pid)
		}
	}
}

func (b *namespaceDiscovery) snapshot(gen uint64) *namespaceSnapshot {
	idx := &namespaceSnapshot{byAddress: map[netip.Addr][]*trafficNamespace{}, boot: b.boot, births: b.births, generation: gen}
	spaces := map[string]*trafficNamespace{}
	for pid, ns := range b.known {
		if ns == "" {
			continue
		}
		space := spaces[ns]
		if space == nil {
			space = &trafficNamespace{id: ns}
			spaces[ns] = space
			for ip := range b.addresses[ns] {
				idx.byAddress[ip] = append(idx.byAddress[ip], space)
			}
		}
		space.pids = append(space.pids, pid.name)
	}
	return idx
}

// The intr line can exceed bufio.Scanner's token limit on large systems.
func procTaskBirths(root string) (uint64, bool) {
	raw, err := os.ReadFile(filepath.Join(root, "stat"))
	if err != nil {
		return 0, false
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		if v, ok := strings.CutPrefix(line, "processes "); ok {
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
		if r.Start.IsZero() {
			continue
		}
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
			// btime truncates to seconds and proc starttime to USER_HZ ticks.
			// The latest possible process start must predate this connection.
			r.Start = r.Start.Add(-time.Second - 10*time.Millisecond)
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
