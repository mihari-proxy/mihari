package runtime

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/diagnostics"
	"github.com/mihari-proxy/mihari/internal/mihomo"
	"github.com/mihari-proxy/mihari/internal/platform"
	"github.com/mihari-proxy/mihari/internal/traffic"
)

func (m *Manager) notifyTrafficSettings() {
	if m.trafficHistory != nil {
		m.trafficHistory.Changed()
	}
}

type trafficSampler struct {
	m               *Manager
	catalogRevision uint64
	subscription    string
	refreshed       time.Time
	nodes           map[string]bool
	resolver        *platform.TrafficProcessResolver
}

func (m *Manager) newTrafficHistory(path string, resolve func(context.Context, []platform.TrafficProcessRequest) map[string]platform.TrafficProcessMatch) *traffic.Service {
	sampler := &trafficSampler{m: m}
	if resolve == nil {
		sampler.resolver = &platform.TrafficProcessResolver{}
		resolve = sampler.resolver.Lookup
	}
	return traffic.New(traffic.Options{Path: path, Preferences: func() protocol.TrafficPreferences { return m.TUIPreferences().Traffic }, Sample: sampler.sample, Resolve: resolve, Report: func(ctx context.Context, op string, err error) { m.reportWarning(ctx, "traffic", op, err) }})
}

func (s *trafficSampler) sample(ctx context.Context) (traffic.Scope, mihomo.Connections, error) {
	m := s.m
	before := m.store.Load()
	scope := traffic.Scope{Started: before.Core.StartedAt, PID: before.Core.PID, Subscription: before.ActiveSubscription, Egress: m.settingsSnapshot().EgressInterface}
	source, ok := m.controller.(interface {
		StatisticsSnapshot(context.Context) (mihomo.Connections, error)
	})
	if before.Core.Status == "stopped" {
		return scope, mihomo.Connections{}, traffic.ErrCoreStopped
	}
	if before.Core.Status != "running" || before.Core.PID == 0 {
		return scope, mihomo.Connections{}, fmt.Errorf("traffic core unavailable (status %q, PID %d)", before.Core.Status, before.Core.PID)
	}
	if !ok {
		return scope, mihomo.Connections{}, errors.New("traffic core unavailable")
	}
	raw, err := source.StatisticsSnapshot(ctx)
	if err != nil {
		return scope, mihomo.Connections{}, err
	}
	scope.ObservedAt = time.Now()
	if s.resolver != nil {
		scope.ProcessGeneration = s.resolver.Refresh(ctx)
	}
	if scope.Subscription == "" {
		s.nodes = nil
		s.subscription = ""
	} else if s.subscription != scope.Subscription || s.catalogRevision != before.Config.ObservedRevision || time.Since(s.refreshed) >= time.Minute {
		global, globalErr := m.Proxies(ctx)
		var providers mihomo.ProxyProviders
		var providerErr error
		if _, supported := m.controller.(proxyProviderController); supported {
			providers, providerErr = m.proxyProviders(ctx)
		}
		catalog, _, _ := resolveProxyCatalog(global, providers)
		s.nodes = make(map[string]bool, len(catalog.Proxies))
		for name := range catalog.Proxies {
			s.nodes[name] = true
		}
		s.subscription = scope.Subscription
		s.catalogRevision = before.Config.ObservedRevision
		s.refreshed = time.Time{}
		if err := errors.Join(globalErr, providerErr); err != nil {
			m.reportWarning(ctx, "traffic", "catalog.refresh", err)
		} else {
			s.refreshed = time.Now()
		}
	}
	scope.Nodes = s.nodes
	for _, sub := range before.Subscriptions {
		if sub.ID == scope.Subscription {
			scope.SubscriptionName = sub.Name
			break
		}
	}
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		m.reportWarning(ctx, "traffic", "source.interfaces", err)
	} else {
		scope.Local = map[netip.Addr]bool{}
		for _, addr := range addresses {
			prefix, err := netip.ParsePrefix(addr.String())
			if err == nil {
				scope.Local[prefix.Addr().Unmap()] = true
				scope.Networks = append(scope.Networks, prefix.Masked())
			}
		}
	}
	after := m.store.Load()
	if after.Core.PID != scope.PID || !after.Core.StartedAt.Equal(scope.Started) || after.Core.Status != "running" {
		return scope, mihomo.Connections{}, errors.New("core changed during traffic observation")
	}
	if after.ActiveSubscription != before.ActiveSubscription || after.Config.ObservedRevision != before.Config.ObservedRevision {
		scope.Nodes = nil
	}
	return scope, raw, nil
}

// TrafficHistory reads instance-wide statistics via the authenticated control plane.
func (m *Manager) TrafficHistory(ctx context.Context, q protocol.TrafficQuery) (protocol.TrafficReport, error) {
	if m.trafficHistory == nil || !m.businessMutationAllowed() {
		return protocol.TrafficReport{}, protocol.APIError{Code: protocol.CodeInvalidState, Message: "Traffic history is unavailable"}
	}
	result, err := m.trafficHistory.Query(ctx, q)
	if err != nil {
		code := protocol.CodeDataFailure
		if errors.Is(err, traffic.ErrQuery) {
			code = protocol.CodeInvalidArgument
		}
		return result, diagnostics.Wrap(protocol.APIError{Code: code, Message: "Query traffic history"}, err)
	}
	return result, nil
}
