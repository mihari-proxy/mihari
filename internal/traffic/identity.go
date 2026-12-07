package traffic

import (
	"github.com/mihari-proxy/mihari/internal/mihomo"
	"github.com/mihari-proxy/mihari/internal/platform"
)

type processResult struct {
	retried  bool
	tried    bool
	instance string
}
type identities struct {
	active map[string]processResult
	queue  []platform.TrafficProcessRequest
}

func (q *identities) observe(scope Scope, cs []mihomo.Connection) {
	active := make(map[string]processResult, len(cs))
	for _, c := range cs {
		d := dimensions(scope, c)
		if d.Kind != "local" {
			continue
		}
		result, exists := q.active[d.Pending]
		active[d.Pending] = result
		if exists {
			continue
		}
		m := c.Metadata
		q.queue = append(q.queue, platform.TrafficProcessRequest{Key: d.Pending, Start: c.Start, Network: m.Network, ProcessPath: m.ProcessPath, Process: m.Process, SourceIP: m.SourceIP, SourcePort: m.SourcePort, DestIP: m.DestinationIP, DestPort: m.DestinationPort, InboundIP: m.InboundIP, InboundPort: m.InboundPort})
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
func (q *identities) finish(requests []platform.TrafficProcessRequest, found map[string]string, interrupted bool, b *batch) {
	for _, r := range requests {
		instance := ""
		if previous, ok := q.active[r.Key]; ok {
			// A deadline may interrupt a scan before its sockets are inspected. Give
			// live connections one more attempt behind the rest of the queued work.
			if interrupted && found[r.Key] == "" && !previous.retried {
				previous.retried = true
				q.active[r.Key] = previous
				q.queue = append(q.queue, r)
				continue
			}
			instance = found[r.Key]
			q.active[r.Key] = processResult{tried: true, instance: instance}
		}
		b.Resolved[r.Key] = instance
	}
}
