package traffic

import (
	"github.com/mihari-proxy/mihari/internal/mihomo"
	"net/netip"
	"testing"
	"time"
)

func TestObservation_NewConnectionAcrossMinuteAndSubscriptionSwitch(t *testing.T) {
	at := time.Date(2026, 12, 7, 9, 59, 58, 0, time.UTC)
	scope := Scope{PID: 123, Started: at.Add(-time.Hour), Subscription: "work", Nodes: map[string]bool{"JP": true}, Local: map[netip.Addr]bool{}}
	var a accounting
	b := newBatch()
	a.observe(at, scope, mihomo.Connections{DownloadTotal: 800}, &b)
	c := mihomo.Connection{ID: "conn", Start: at.Add(time.Second), Download: 5, Chains: []string{"JP", "Auto"}, Metadata: mihomo.ConnectionMetadata{ProcessPath: "/opt/firefox", SourceIP: "127.0.0.1"}}
	now := at.Add(5 * time.Second)
	a.observe(now, scope, mihomo.Connections{DownloadTotal: 805, Connections: []mihomo.Connection{c}}, &b)
	scope.Subscription = "personal"
	c.Download += 20
	a.observe(now.Add(5*time.Second), scope, mihomo.Connections{DownloadTotal: 825, Connections: []mihomo.Connection{c}}, &b)
	sums := map[string]int64{}
	for k, v := range b.Facts {
		if k.Minute != now.Truncate(time.Minute).Unix() || k.Program != "/opt/firefox" || k.Kind != "local" || k.Node != "JP" {
			t.Fatalf("unexpected dimensions %+v", k)
		}
		sums[k.Subscription] += v.Download
	}
	if sums["work"] != 5 || sums["personal"] != 20 || b.Core[now.Truncate(time.Minute).Unix()].Gap || b.Core[now.Truncate(time.Minute).Unix()].Download != 25 {
		t.Fatalf("wrong attribution: %v %+v", sums, b.Core)
	}
}
