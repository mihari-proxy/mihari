package platform

import (
	"context"
	"fmt"

	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// TrafficProcessRequest describes the application socket observed in a core snapshot.
type TrafficProcessRequest struct {
	Key, Network, SourceIP, SourcePort, DestIP, DestPort, InboundIP, InboundPort, ProcessPath, Process string
	Container, TUN                                                                                     bool
	Start                                                                                              time.Time
}

// TrafficProcessMatch identifies a verified process and an executable recovered for a missing program.
type TrafficProcessMatch struct {
	Instance, Path string
	Container      bool
}

type flowTuple struct {
	network     string
	local, peer netip.AddrPort
}
type flowOwner struct {
	pid     int
	path    string
	started time.Time
}
type ownerTables map[flowTuple][]flowOwner

func flowAddress(ip, port string) netip.AddrPort {
	a, err := netip.ParseAddr(ip)
	p, perr := strconv.ParseUint(port, 10, 16)
	if err != nil || perr != nil || p == 0 || a.IsUnspecified() {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(a.Unmap(), uint16(p))
}

func (r TrafficProcessRequest) tuples() []flowTuple {
	nw := strings.ToLower(r.Network)
	src := flowAddress(r.SourceIP, r.SourcePort)
	if !src.IsValid() || (nw != "tcp" && nw != "udp") {
		return nil
	}
	var out []flowTuple
	for _, remote := range []netip.AddrPort{flowAddress(r.InboundIP, r.InboundPort), flowAddress(r.DestIP, r.DestPort)} {
		if remote.IsValid() {
			out = append(out, flowTuple{nw, src, remote})
		}
	}
	if nw == "udp" && (!r.Container || len(out) > 0) {
		out = append(out, flowTuple{nw, src, netip.AddrPort{}})
		// Unconnected UDP sockets may bind a wildcard on the observed interface's
		// address family. Consider both wildcard and specific owners for ambiguity.
		wildcard := netip.IPv6Unspecified()
		if src.Addr().Is4() {
			wildcard = netip.IPv4Unspecified()
			// The OS tables do not expose IPV6_V6ONLY. A :: bind on this
			// port can conflict with IPv4 owners, but cannot prove one.
			out = append(out, flowTuple{nw, netip.AddrPortFrom(netip.IPv6Unspecified(), src.Port()), netip.AddrPort{}})
		}
		out = append(out, flowTuple{nw, netip.AddrPortFrom(wildcard, src.Port()), netip.AddrPort{}})
	}
	return out
}

func matchTrafficProcesses(requests []TrafficProcessRequest, owners ownerTables) map[string]TrafficProcessMatch {
	result := make(map[string]TrafficProcessMatch)
	for _, r := range requests {
		if m, ok := matchTrafficProcess(r, owners); ok {
			result[r.Key] = m
		}
	}
	return result
}

func matchTrafficProcess(r TrafficProcessRequest, owners ownerTables) (TrafficProcessMatch, bool) {
	var found flowOwner
	ambiguous := false
	sameFamilyMatch := false
	connectedMatch := false
	tuples := r.tuples()
	if len(tuples) == 0 {
		return TrafficProcessMatch{}, false
	}
	// The first tuple always carries the concrete observed source.
	sourceV4 := tuples[0].local.Addr().Is4()
	for _, tuple := range tuples {
		for _, candidate := range owners[tuple] {
			if tuple.peer.IsValid() {
				connectedMatch = true
			}
			if tuple.local.Addr().Is4() == sourceV4 {
				sameFamilyMatch = true
			}
			if candidate.pid <= 0 || (found.pid != 0 && found != candidate) {
				ambiguous = true
			}
			found = candidate
		}
	}
	if !sameFamilyMatch || ambiguous || found.pid <= 0 || found.started.IsZero() || r.Start.IsZero() || found.started.After(r.Start) {
		return TrafficProcessMatch{}, false
	}
	if r.Container && !connectedMatch {
		return TrafficProcessMatch{}, false
	}
	if r.ProcessPath != "" {
		if !trafficExecutableEqual(filepath.Clean(r.ProcessPath), filepath.Clean(found.path)) {
			return TrafficProcessMatch{}, false
		}
	} else if r.Process != "" {
		if !trafficExecutableEqual(r.Process, filepath.Base(found.path)) {
			return TrafficProcessMatch{}, false
		}
	} else if !r.Container || !filepath.IsAbs(found.path) {
		return TrafficProcessMatch{}, false
	}
	match := TrafficProcessMatch{Container: r.Container}
	if r.Container && r.ProcessPath == "" && r.Process == "" {
		match.Path = found.path
	}
	match.Instance = fmt.Sprintf("PID %d · %s", found.pid, found.started.UTC().Format(time.RFC3339Nano))
	return match, true
}

// Lookup batches local socket and executable evidence. Missing keys
// identify connections whose process instance could not be verified.
func (p *TrafficProcessResolver) Lookup(ctx context.Context, requests []TrafficProcessRequest) map[string]TrafficProcessMatch {
	var local, containers []TrafficProcessRequest
	for _, r := range requests {
		if r.Container {
			containers = append(containers, r)
		} else if r.ProcessPath != "" || r.Process != "" {
			local = append(local, r)
		}
	}
	out := lookupTrafficGroup(ctx, local, trafficSocketOwners)
	if len(containers) > 0 {
		p.lookupContainers(ctx, containers, out)
	}
	return out
}

func lookupTrafficGroup(ctx context.Context, requests []TrafficProcessRequest, inspect func(context.Context, map[flowTuple]bool) ownerTables) map[string]TrafficProcessMatch {
	wanted := make(map[flowTuple]bool)
	for _, r := range requests {
		for _, tuple := range r.tuples() {
			wanted[tuple] = true
		}
	}
	if ctx.Err() != nil || len(wanted) == 0 {
		return map[string]TrafficProcessMatch{}
	}
	owners := inspect(ctx, wanted)
	if ctx.Err() != nil {
		return map[string]TrafficProcessMatch{}
	}
	return matchTrafficProcesses(requests, owners)
}
