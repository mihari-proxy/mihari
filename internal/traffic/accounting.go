// Package traffic accounts for sampled mihomo usage in minute buckets.
package traffic

import (
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/mihomo"
	"net/netip"
	"strconv"
	"time"
)

// Scope identifies the running core and configuration in effect at observation.
type Scope struct {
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
	Gaps     []gap
	Facts    map[fact]protocol.TrafficBytes
	Core     map[int64]bucket
	Seen     time.Time
	Resolved map[string]string
}

func newBatch() batch {
	return batch{Facts: map[fact]protocol.TrafficBytes{}, Core: map[int64]bucket{}, Resolved: map[string]string{}}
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
	a.identities.observe(scope, s.Connections)
	previous := make(map[string]protocol.TrafficBytes, len(s.Connections))
	for _, c := range s.Connections {
		v := protocol.TrafficBytes{Upload: c.Upload, Download: c.Download}
		previous[c.ID] = v
		before, ok := a.previous[c.ID]
		if !continuous && !freshCore {
			continue
		}
		if ok && continuous {
			if v.Upload < before.Upload || v.Download < before.Download {
				observed.Gap = true
				continue
			}
			v.Upload -= before.Upload
			v.Download -= before.Download
		} else if c.Start.Before(a.last) || c.Start.IsZero() || c.Start.After(now) {
			continue
		}
		if v.Upload == 0 && v.Download == 0 {
			continue
		}
		k := fact{Minute: minute, Dimensions: dimensions(scope, c)}
		if r := a.identities.active[k.Pending]; r.tried {
			k.Instance = r.instance
			k.Pending = ""
		}
		total := b.Facts[k]
		total.Upload += v.Upload
		total.Download += v.Download
		b.Facts[k] = total
	}
	b.Core[minute] = observed
	b.Seen = now
	a.previous = previous
	a.scope = scope
	a.core = current
	a.last = now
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
	if d.Kind == "local" {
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
