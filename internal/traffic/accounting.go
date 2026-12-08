// Package traffic accounts for sampled mihomo usage in minute buckets.
package traffic

import (
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/mihomo"
	"github.com/mihari-proxy/mihari/internal/platform"
	"net/netip"
	"strconv"
	"time"
)

// Scope identifies the running core and configuration in effect at observation.
type Scope struct {
	ProcessGeneration uint64
	// ObservedAt is when the snapshot read completed, before enrichment.
	ObservedAt                             time.Time
	PID                                    int
	Started                                time.Time
	Subscription, SubscriptionName, Egress string
	Nodes                                  map[string]bool
	Local                                  map[netip.Addr]bool
	Networks                               []netip.Prefix
}

// Dimensions retains the evidence available for one connection delta.
type Dimensions struct {
	Source, Kind, Program, ProgramKey, Node, Provider, Subscription, SubscriptionName, Egress, Outbound, Instance, Pending string
}
type fact struct {
	Minute int64
	Dimensions
}
type bucket struct {
	protocol.TrafficBytes
	Gap bool
}
type gap struct {
	Start, End int64
	Stopped    bool
}
type batch struct {
	Closures    map[string]observedClose
	Connections map[sampledKey]sampledConnection
	Gaps        []gap
	Facts       map[fact]protocol.TrafficBytes
	Core        map[int64]bucket
	Seen        time.Time
	Resolved    map[string]platform.TrafficProcessMatch
}

func newBatch() batch {
	return batch{Closures: map[string]observedClose{}, Connections: map[sampledKey]sampledConnection{}, Facts: map[fact]protocol.TrafficBytes{}, Core: map[int64]bucket{}, Resolved: map[string]platform.TrafficProcessMatch{}}
}

type accounting struct {
	identities identities
	last       time.Time
	scope      Scope
	core       protocol.TrafficBytes
	previous   map[string]protocol.TrafficBytes
}

func (a *accounting) observe(now time.Time, scope Scope, s mihomo.Connections, b *batch) {
	minute := now.Truncate(time.Minute).Unix()
	observed := b.Core[minute]
	current := protocol.TrafficBytes{Upload: s.UploadTotal, Download: s.DownloadTotal}
	same := scope.PID == a.scope.PID && scope.Started.Equal(a.scope.Started)
	active := !a.last.IsZero()
	continuous := active && same && current.Upload >= a.core.Upload && current.Download >= a.core.Download
	freshCore := active && !same && scope.Started.After(a.last) && !scope.Started.After(now)
	if continuous {
		observed.Upload += current.Upload - a.core.Upload
		observed.Download += current.Download - a.core.Download
	} else if active {
		observed.Gap = true
		if freshCore {
			observed.Upload += current.Upload
			observed.Download += current.Download
		}
	}
	a.identities.observe(scope, s.Connections, b)
	elapsed := now.Sub(a.last).Seconds()
	previous := make(map[string]protocol.TrafficBytes, len(s.Connections))
	for _, c := range s.Connections {
		v := protocol.TrafficBytes{Upload: c.Upload, Download: c.Download}
		previous[c.ID] = v
		before, ok := a.previous[c.ID]
		var delta, rate protocol.TrafficBytes
		rateObserved := false
		if ok && continuous {
			if v.Upload < before.Upload || v.Download < before.Download {
				observed.Gap = true
			} else {
				delta = protocol.TrafficBytes{Upload: v.Upload - before.Upload, Download: v.Download - before.Download}
				if elapsed > 0 {
					rateObserved = true
					rate.Upload = sampledByteRate(delta.Upload, elapsed)
					rate.Download = sampledByteRate(delta.Download, elapsed)
				}
			}
		} else if (continuous || freshCore) && !c.Start.IsZero() && !c.Start.Before(a.last) && !c.Start.After(now) {
			delta = v
		}
		k := fact{Minute: minute, Dimensions: dimensions(scope, c)}
		key := k.Pending
		if key == "" {
			key = connectionKey(scope, c.ID)
		}
		if r := a.identities.active[k.Pending]; r.tried {
			k.applyMatch(r.match)
			if c.Metadata.ProcessPath == "" && r.match.Path != "" {
				c.Metadata.ProcessPath = r.match.Path
			}
			k.Pending = ""
		}
		rk := sampledKey{k, key}
		sample := b.Connections[rk]
		sample.last = now
		sample.connection = c
		sample.rateObserved = rateObserved
		sample.rate = rate
		sample.Upload += delta.Upload
		sample.Download += delta.Download
		b.Connections[rk] = sample
		if delta.Upload == 0 && delta.Download == 0 {
			continue
		}
		total := b.Facts[k]
		total.Upload += delta.Upload
		total.Download += delta.Download
		b.Facts[k] = total
	}
	if continuous && now.After(a.last) {
		for id := range a.previous {
			if _, present := previous[id]; !present {
				b.Closures[connectionKey(scope, id)] = observedClose{minute: a.last.Truncate(time.Minute).Unix(), at: now}
			}
		}
	}
	b.Core[minute] = observed
	b.Seen = now
	a.previous = previous
	a.scope = scope
	a.core = current
	a.last = now
}

func (d *Dimensions) applyMatch(m platform.TrafficProcessMatch) {
	d.Instance = m.Instance
	if m.Container {
		d.Kind = "local"
	}
	if d.ProgramKey == "" && m.Path != "" {
		d.Program = m.Path
		d.ProgramKey = "path:" + m.Path
	}
}

func dimensions(scope Scope, c mihomo.Connection) Dimensions {
	d := Dimensions{Egress: scope.Egress, Program: c.Metadata.ProcessPath, Source: c.Metadata.SourceIP, Kind: "unknown", Outbound: "unknown"}
	if d.Program != "" {
		d.ProgramKey = "path:" + d.Program
	} else if c.Metadata.Process != "" {
		d.Program = c.Metadata.Process
		d.ProgramKey = "name:" + d.Program
	}
	if ip, err := netip.ParseAddr(d.Source); err == nil {
		ip = ip.Unmap()
		if ip.IsLoopback() || scope.Local[ip] {
			d.Kind = "local"
		} else {
			for _, prefix := range scope.Networks {
				if prefix.Contains(ip) {
					d.Kind = "lan"
					break
				}
			}
		}
	}
	if d.Kind == "local" || (platform.SupportsTrafficNamespaces && (c.Metadata.Network == "tcp" || c.Metadata.Network == "udp")) {
		d.Pending = connectionKey(scope, c.ID)
	}
	if len(c.Chains) > 0 {
		d.Node = c.Chains[0]
		d.Outbound = "proxy"
		switch d.Node {
		case "DIRECT":
			d.Outbound = "direct"
		case "REJECT", "REJECT-DROP":
			d.Outbound = "rejected"
		}
		if scope.Nodes[d.Node] {
			d.Subscription = scope.Subscription
			d.SubscriptionName = scope.SubscriptionName
		}
	}
	if len(c.ProviderChains) > 0 {
		d.Provider = c.ProviderChains[0]
	}
	return d
}

func connectionKey(scope Scope, id string) string {
	return strconv.Itoa(scope.PID) + "/" + strconv.FormatInt(scope.Started.UnixNano(), 10) + "/" + id
}
