package traffic

import (
	"strings"

	"github.com/mihari-proxy/mihari/internal/mihomo"
	"github.com/mihari-proxy/mihari/internal/platform"
)

type processResult struct {
	generation      uint64
	awaitingRefresh bool
	retried         bool
	tried           bool
	match           platform.TrafficProcessMatch
}
type identities struct {
	active map[string]processResult
	queue  []platform.TrafficProcessRequest
}

func (q *identities) observe(scope Scope, cs []mihomo.Connection, b *batch) {
	active := make(map[string]processResult, len(cs))
	for _, c := range cs {
		d := dimensions(scope, c)
		if d.Pending == "" {
			continue
		}
		result, exists := q.active[d.Pending]
		active[d.Pending] = result
		if exists && !(result.awaitingRefresh && result.generation != scope.ProcessGeneration) {
			continue
		}
		active[d.Pending] = processResult{generation: scope.ProcessGeneration}
		m := c.Metadata
		tun := strings.EqualFold(m.Type, "tun")
		container := d.Kind != "local" || (platform.SupportsTrafficNamespaces && tun && m.ProcessPath == "" && m.Process == "")
		q.queue = append(q.queue, platform.TrafficProcessRequest{
			Key: d.Pending, Container: container, TUN: tun, Start: c.Start,
			Network: m.Network, ProcessPath: m.ProcessPath, Process: m.Process,
			SourceIP: m.SourceIP, SourcePort: m.SourcePort, DestIP: m.DestinationIP, DestPort: m.DestinationPort,
			InboundIP: m.InboundIP, InboundPort: m.InboundPort,
		})
	}
	for key, r := range q.active {
		if _, ok := active[key]; !ok && r.awaitingRefresh {
			b.Resolved[key] = platform.TrafficProcessMatch{}
		}
	}
	q.active = active
}
func (q *identities) take(n int) []platform.TrafficProcessRequest {
	n = min(n, len(q.queue))
	if n == 0 {
		return nil
	}
	group := append([]platform.TrafficProcessRequest(nil), q.queue[:n]...)
	clear(q.queue[:n])
	q.queue = q.queue[n:]
	if len(q.queue) == 0 {
		q.queue = nil
	}
	return group
}
func (q *identities) finish(requests []platform.TrafficProcessRequest, found map[string]platform.TrafficProcessMatch, interrupted bool, b *batch) {
	for _, r := range requests {
		var match platform.TrafficProcessMatch
		if previous, ok := q.active[r.Key]; ok {
			// A deadline may interrupt a scan before its sockets are inspected. Give
			// live connections one more attempt behind the rest of the queued work.
			if interrupted && found[r.Key].Instance == "" && !previous.retried {
				previous.retried = true
				q.active[r.Key] = previous
				q.queue = append(q.queue, r)
				continue
			}
			match = found[r.Key]
			if r.Container && match.Instance == "" {
				previous.awaitingRefresh = true
				q.active[r.Key] = previous
				continue
			}
			q.active[r.Key] = processResult{tried: true, match: match}
		}
		b.Resolved[r.Key] = match
	}
}
