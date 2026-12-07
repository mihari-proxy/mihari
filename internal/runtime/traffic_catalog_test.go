package runtime

import (
	"context"
	"errors"
	"testing"

	"github.com/mihari-proxy/mihari/internal/mihomo"
	"github.com/mihari-proxy/mihari/internal/state"
	"github.com/mihari-proxy/mihari/internal/traffic"
)

type trafficCatalogFixture struct {
	*fakeController
	node    string
	failure error
}

func (c trafficCatalogFixture) StatisticsSnapshot(context.Context) (mihomo.Connections, error) {
	return mihomo.Connections{}, nil
}
func (c trafficCatalogFixture) Proxies(context.Context) (mihomo.Proxies, error) {
	if c.failure != nil {
		return mihomo.Proxies{}, c.failure
	}
	return mihomo.Proxies{Proxies: map[string]mihomo.Proxy{c.node: {}}}, nil
}

func TestTrafficCatalog_EmptySubscriptionInvalidatesPriorNodes(t *testing.T) {
	snapshot := state.Snapshot{Core: state.CoreState{PID: 1, Status: "running"}, ActiveSubscription: "work"}
	store := state.NewStore(snapshot)
	controller := &trafficCatalogFixture{fakeController: &fakeController{}, node: "old"}
	manager := New(Options{Store: store, Controller: controller})
	sampler := trafficSampler{m: manager}
	read := func(want string) {
		t.Helper()
		scoped, _, err := sampler.sample(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if want == "" && len(scoped.Nodes) != 0 || want != "" && !scoped.Nodes[want] {
			t.Fatalf("subscription %q: nodes=%v, want %q", scoped.Subscription, scoped.Nodes, want)
		}
	}
	read("old")
	snapshot.ActiveSubscription = ""
	store.Store(snapshot)
	read("")
	controller.node = "new"
	snapshot.ActiveSubscription = "work"
	store.Store(snapshot)
	read("new")
	snapshot.Config.ObservedRevision++
	store.Store(snapshot)
	controller.failure = errors.New("offline")
	read("")
	controller.failure = nil
	controller.node = "recovered"
	read("recovered")
}

func TestTrafficSampler_OnlyStoppedCoreIsExpectedIdle(t *testing.T) {
	for _, status := range []string{"stopped", "backoff", "degraded", "starting", "missing", "running"} {
		t.Run(status, func(t *testing.T) {
			store := state.NewStore(state.Snapshot{Core: state.CoreState{Status: status}})
			sampler := trafficSampler{m: New(Options{Store: store})}
			_, _, err := sampler.sample(t.Context())
			if err == nil || errors.Is(err, traffic.ErrCoreStopped) != (status == "stopped") {
				t.Fatalf("core status %q without PID returned %v", status, err)
			}
		})
	}
}
