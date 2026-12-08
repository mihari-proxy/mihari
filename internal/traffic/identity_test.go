package traffic

import (
	"github.com/mihari-proxy/mihari/internal/mihomo"
	"github.com/mihari-proxy/mihari/internal/platform"
	"net/netip"
	"testing"
	"time"
)

func TestIdentificationClosedConnectionStillAttempted(t *testing.T) {
	scope := Scope{PID: 2, Started: time.Unix(1, 0)}
	c := mihomo.Connection{ID: "a", Start: time.Unix(2, 0), Metadata: mihomo.ConnectionMetadata{SourceIP: "127.0.0.1", SourcePort: "12000"}}
	b := newBatch()
	var q identities
	q.observe(scope, []mihomo.Connection{c}, &b)
	q.observe(scope, nil, &b)
	group := q.take(4)
	if len(group) != 1 {
		t.Fatalf("closed connection was never sent for identification: %d", len(group))
	}
	q.finish(group, map[string]platform.TrafficProcessMatch{group[0].Key: {Instance: "reused endpoint"}}, false, &b)
	if id, ok := b.Resolved[group[0].Key]; !ok || id.Instance != "" {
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
			ids.observe(scope, []mihomo.Connection{conn}, &batch{})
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
			found := map[string]platform.TrafficProcessMatch{}
			if tc.success {
				found[work[0].Key] = platform.TrafficProcessMatch{Instance: "PID verified"}
			}
			ids.finish(retry, found, !tc.success, &b)
			if len(ids.queue) != 0 || !ids.active[work[0].Key].tried || b.Resolved[work[0].Key] != found[work[0].Key] {
				t.Fatalf("unexpected final repair: %+v", b.Resolved)
			}
		})
	}
}

func TestBridgeConnectionQueuedForProgramLookup(t *testing.T) {
	if !platform.SupportsTrafficNamespaces {
		t.Skip("Linux network namespaces")
	}
	scope := Scope{PID: 1, Networks: []netip.Prefix{netip.MustParsePrefix("172.18.0.0/16")}}
	conn := mihomo.Connection{ID: "bridge", Start: time.Now(), Metadata: mihomo.ConnectionMetadata{Network: "tcp", SourceIP: "172.18.0.4", SourcePort: "50123", InboundIP: "172.18.0.1", InboundPort: "7890"}}
	var ids identities
	ids.observe(scope, []mihomo.Connection{conn}, &batch{})
	if len(ids.take(128)) != 1 {
		t.Fatal("bridge connection with missing program was skipped")
	}
}

func TestContainerColdMissRetriesAfterIndexPublication(t *testing.T) {
	if !platform.SupportsTrafficNamespaces {
		t.Skip("Linux namespaces")
	}
	conn := mihomo.Connection{ID: "tun", Metadata: mihomo.ConnectionMetadata{Type: "Tun", SourceIP: "198.18.0.1", Network: "tcp"}}
	scope := Scope{Local: map[netip.Addr]bool{netip.MustParseAddr("198.18.0.1"): true}}
	b := newBatch()
	var ids identities
	observe := func() { ids.observe(scope, []mihomo.Connection{conn}, &b) }
	observe()
	work := ids.take(128)
	if len(work) != 1 || !work[0].Container || !work[0].TUN {
		t.Fatal("local TUN bypassed namespace lookup")
	}
	ids.finish(work, nil, false, &b)
	observe()
	if len(b.Resolved) != 0 || len(ids.queue) != 0 {
		t.Fatal("unpublished index triggered repeated lookup")
	}
	scope.ProcessGeneration++
	observe()
	work = ids.take(128)
	if len(work) != 1 {
		t.Fatal("published index did not retry live connection")
	}
	ids.finish(work, nil, false, &b)
	ids.observe(scope, nil, &b)
	if len(b.Resolved) != 1 {
		t.Fatal("closed connection kept pending")
	}
}
