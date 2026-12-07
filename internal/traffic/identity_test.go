package traffic

import (
	"github.com/mihari-proxy/mihari/internal/mihomo"
	"testing"
	"time"
)

func TestIdentificationClosedConnectionStillAttempted(t *testing.T) {
	scope := Scope{PID: 2, Started: time.Unix(1, 0)}
	c := mihomo.Connection{ID: "a", Start: time.Unix(2, 0), Metadata: mihomo.ConnectionMetadata{SourceIP: "127.0.0.1", SourcePort: "12000"}}
	var q identities
	q.observe(scope, []mihomo.Connection{c})
	q.observe(scope, nil)
	group := q.take(4)
	if len(group) != 1 {
		t.Fatalf("closed connection was never sent for identification: %d", len(group))
	}
	b := newBatch()
	q.finish(group, map[string]string{group[0].Key: "reused endpoint"}, &b)
	if id, ok := b.Resolved[group[0].Key]; !ok || id != "" {
		t.Fatalf("wrong attribution for vanished connection %v", b.Resolved)
	}
}
