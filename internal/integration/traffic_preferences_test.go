package integration

import (
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	controlclient "github.com/mihari-proxy/mihari/internal/control/client"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/control/server"
	"github.com/mihari-proxy/mihari/internal/onboarding"
	"github.com/mihari-proxy/mihari/internal/preferences"
	runtimeapi "github.com/mihari-proxy/mihari/internal/runtime"
	"github.com/mihari-proxy/mihari/internal/state"
)

func TestTrafficPreferences_SetupAndSubsequentEdits(t *testing.T) {
	dir := t.TempDir()
	newClient := func(required bool) *controlclient.Client {
		prefs, err := preferences.Open(filepath.Join(dir, "tui.json"))
		if err != nil {
			t.Fatal(err)
		}
		ob, err := onboarding.Open(onboarding.Options{StatePath: filepath.Join(dir, "onboarding.json"), InitialSetupRequired: required, OfferTrafficChoice: required})
		if err != nil {
			t.Fatal(err)
		}
		st := state.NewStore(state.Snapshot{Health: "ok"})
		m := runtimeapi.New(runtimeapi.Options{Store: st, Preferences: prefs, Onboarding: ob})
		srv := httptest.NewServer(server.New(server.Options{Runtime: m, Store: st, Onboarding: m, Token: "test"}).Handler())
		t.Cleanup(srv.Close)
		return controlclient.NewHTTP(srv.URL, "test", srv.Client())
	}
	ctx := t.Context()
	c := newClient(true)
	initial, err := c.Onboarding(ctx)
	if err != nil || initial.TrafficChoice == nil || !*initial.TrafficChoice {
		t.Fatalf("new install: %+v %v", initial, err)
	}
	before, err := c.TUIPreferences(ctx)
	if err != nil || before.EffectiveTraffic().Enabled {
		t.Fatalf("unsubmitted choice enabled: %+v %v", before, err)
	}
	yes := true
	_, err = c.UpdateOnboarding(ctx, protocol.OnboardingUpdateRequest{OperationID: "finish-setup", ExecutionMode: protocol.ExecutionModeSetup, Complete: &yes, TrafficEnabled: &yes})
	if err != nil {
		t.Fatal(err)
	}
	c = newClient(false)
	p, err := c.TUIPreferences(ctx)
	want := protocol.DefaultTrafficPreferences()
	want.Enabled = true
	want.IntervalSeconds = 1
	if err != nil || p.EffectiveTraffic() != want {
		t.Fatalf("restarted settings: %+v %v", p, err)
	}
	p, err = c.UpdateTUIPreferences(ctx, protocol.UpdateTUIPreferencesRequest{OperationID: "only-lan", TrafficIncludeLAN: &yes, IfRevision: &p.Revision})
	want.IncludeLAN = true
	if err != nil || p.EffectiveTraffic() != want {
		t.Fatalf("view edit lost setup choice: %+v %v", p, err)
	}
	want.Enabled = false
	want.RetentionDays = 1
	want.IntervalSeconds = 30
	p, err = c.UpdateTUIPreferences(ctx, protocol.UpdateTUIPreferencesRequest{OperationID: "settings", Traffic: &want, IfRevision: &p.Revision})
	if err != nil || p.EffectiveTraffic() != want {
		t.Fatalf("F4 settings: %+v %v", p, err)
	}
	c = newClient(false)
	p, err = c.TUIPreferences(ctx)
	if err != nil || p.EffectiveTraffic() != want {
		t.Fatalf("restarted settings: %+v %v", p, err)
	}
	bad := want
	bad.RetentionDays = 1000001
	_, err = c.UpdateTUIPreferences(ctx, protocol.UpdateTUIPreferencesRequest{OperationID: "too-long", Traffic: &bad})
	var api protocol.APIError
	if !errors.As(err, &api) || api.Code != protocol.CodeInvalidArgument {
		t.Fatalf("invalid retention accepted: %v", err)
	}
	after, err := c.TUIPreferences(ctx)
	if err != nil || after.Revision != p.Revision || after.EffectiveTraffic() != want {
		t.Fatalf("rejected save changed settings: %+v, %v", after, err)
	}
	_, err = c.UpdateTUIPreferences(ctx, protocol.UpdateTUIPreferencesRequest{OperationID: "conflicting-traffic", Traffic: &want, TrafficIncludeLAN: &yes})
	if !errors.As(err, &api) || api.Code != protocol.CodeInvalidArgument || !strings.Contains(api.Message, "traffic_include_lan") {
		t.Fatalf("unrelated error for conflicting fields: %v", err)
	}
	_, err = c.UpdateOnboarding(ctx, protocol.OnboardingUpdateRequest{OperationID: "traffic-only", TrafficEnabled: &yes})
	if !errors.As(err, &api) || api.Message != "traffic choice requires final setup completion" {
		t.Fatalf("traffic-only error: %v", err)
	}

}
