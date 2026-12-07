package setup

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

func TestSetupTrafficReview_DefaultAndToggle(t *testing.T) {
	yes := true
	client := &fakeClient{}
	m := New(client, nil)
	m.setupTargetAvailable = true
	m.Update(onboardingResultMsg{status: protocol.OnboardingStatus{TrafficChoice: &yes}})
	m.step = stepReview
	if view := m.View(); !strings.Contains(view, "[x] Record traffic history") || !strings.Contains(view, "Sampling default: 1s") {
		t.Fatalf("review %s", m.View())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	if client.updateCalls != 0 {
		t.Fatalf("edited draft sent %d requests", client.updateCalls)
	}
	if !strings.Contains(m.View(), "[ ] Record traffic history") {
		t.Fatalf("unchecked %s", m.View())
	}
	cmd := m.complete()
	m.Update(cmd())
	if client.update.TrafficEnabled == nil || *client.update.TrafficEnabled || client.update.Complete == nil || !*client.update.Complete {
		t.Fatalf("final target %+v", client.update)
	}
}

func TestAutomaticReadyCoreShowsPendingTrafficReview(t *testing.T) {
	yes := true
	m := New(&fakeClient{}, nil)
	m.SetAutomatic(true)
	m.Update(onboardingResultMsg{status: protocol.OnboardingStatus{TrafficChoice: &yes, MixedAddr: "127.0.0.1:9190", ControllerAddr: "127.0.0.1:9090", WebAddr: "127.0.0.1:9191"}, core: &protocol.CoreStatus{LocalReady: true, LocalVersion: "v1.2.3"}})
	_ = m.resumeFromState()
	if m.step != stepReview || !strings.Contains(m.View(), "[x] Record traffic history") {
		t.Fatalf("missing fresh installation review: %s", m.View())
	}
	if view := m.View(); strings.Contains(view, ui.SetupReviewCoreFailed) || !strings.Contains(view, "v1.2.3") || strings.Contains(view, ui.SetupReviewGeoIPFailed) {
		t.Fatalf("ready installation displayed failure: %s", view)
	}
}

func TestTrafficDraftReload_KeepsEditsUntilOfferChanges(t *testing.T) {
	yes, no := true, false
	m := New(&fakeClient{}, nil)
	load := func(choice *bool) {
		m.Update(onboardingResultMsg{status: protocol.OnboardingStatus{TrafficChoice: choice}})
	}
	load(&yes)
	m.step = stepReview
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	m.refreshInPlace = true
	load(&yes)
	if m.trafficChoice {
		t.Fatal("routine reload discarded user's opt-out")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	m.refreshInPlace = true
	load(&no)
	if m.trafficChoice {
		t.Fatal("stale checkbox after server changed its offer")
	}
}
