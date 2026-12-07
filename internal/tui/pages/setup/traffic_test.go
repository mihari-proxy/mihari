package setup

import (
	tea "charm.land/bubbletea/v2"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"strings"
	"testing"
)

func TestSetupTrafficReview_DefaultAndToggle(t *testing.T) {
	yes := true
	client := &fakeClient{}
	m := New(client, nil)
	m.setupTargetAvailable = true
	m.Update(onboardingResultMsg{status: protocol.OnboardingStatus{TrafficChoice: &yes}})
	m.step = stepReview
	if !strings.Contains(m.View(), "[x] Record traffic history") {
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
