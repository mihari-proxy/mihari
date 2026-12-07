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
	q.finish(group, map[string]string{group[0].Key: "reused endpoint"}, false, &b)
	if id, ok := b.Resolved[group[0].Key]; !ok || id != "" {
		t.Fatalf("wrong attribution for vanished connection %v", b.Resolved)
	}
}

func TestIdentificationTimeoutRetriesAnActiveConnectionOnce(t *testing.T) {
	scope := Scope{PID: 1, Started: time.Unix(1, 0)}
	conn := mihomo.Connection{ID: "A", Metadata: mihomo.ConnectionMetadata{SourceIP: "127.0.0.1"}}
	for _, tc := range []struct {
		name                 string
		interrupted, success bool
	}{
		{"confirmed on retry", true, true}, {"two timeouts", true, false}, {"completed negative lookup", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ids identities
			ids.observe(scope, []mihomo.Connection{conn})
			work := ids.take(128)
			b := newBatch()
			ids.finish(work, nil, tc.interrupted, &b)
			if !tc.interrupted {
				if len(ids.queue) != 0 || !ids.active[work[0].Key].tried {
					t.Fatal("completed unverified result was rescheduled")
				}
				return
			}
			if _, final := b.Resolved[work[0].Key]; final {
				t.Fatal("timed out attempt was treated as definitive")
			}
			retry := ids.take(128)
			if len(retry) != 1 {
				t.Fatalf("queued retries = %d", len(retry))
			}
			found := map[string]string{}
			if tc.success {
				found[work[0].Key] = "PID verified"
			}
			ids.finish(retry, found, !tc.success, &b)
			if len(ids.queue) != 0 || !ids.active[work[0].Key].tried || b.Resolved[work[0].Key] != found[work[0].Key] {
				t.Fatalf("unexpected final repair: %+v", b.Resolved)
			}
		})
	}
}
