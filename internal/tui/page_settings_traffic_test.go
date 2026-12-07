package tui

import (
	"strings"
	"testing"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

func TestTrafficPageSettingsEditAndConfirm(t *testing.T) {
	cfg := protocol.DefaultTrafficPreferences()
	cfg.Enabled = true
	m := NewModel()
	m.preferencesClient = &settingsTestClient{}
	m.applyPreferences(protocol.TUIPreferences{Revision: 7, Traffic: &cfg})
	d := newPageSettings(ui.PageTraffic, m.preferences)
	m.pageSettings = d
	if !strings.Contains(d.view(110, 38), "Retention (days)") {
		t.Fatal("missing retention control")
	}
	d.key("down")
	d.key("space")
	d.key("down")
	if got := d.trafficValue(1); got != "< 1 >" {
		t.Fatalf("default interval shown = %q", got)
	}
	d.key("right")
	d.key("down")
	d.key("enter")
	d.key("7")
	d.key("enter")
	want := protocol.TrafficPreferences{Enabled: false, IntervalSeconds: 5, RetentionDays: 7}
	if d.draftTraffic != want {
		t.Fatalf("edited draft=%+v want=%+v", d.draftTraffic, want)
	}
	if action := d.key("ctrl+s"); action != ModalNone || !strings.Contains(d.view(100, 30), "older than 7 days") {
		t.Fatalf("missing confirmation: %s", d.view(100, 30))
	}
	if action := d.key("esc"); action != ModalNone {
		t.Fatal("escape should return to draft")
	}
	if d.draftTraffic != want {
		t.Fatalf("returning to edit lost draft=%+v", d.draftTraffic)
	}
	d.key("ctrl+s")
	if d.key("enter") != ModalConfirm {
		t.Fatal("save confirmation not accepted")
	}
	cmd := m.savePageSettings()
	if cmd == nil {
		t.Fatal("confirmed save was skipped")
	}
	msg := cmd()
	m.updatePageSettings(msg)
	if saved := m.preferences.EffectiveTraffic(); saved != want {
		t.Fatalf("saved=%+v want=%+v", saved, want)
	}
}

func TestTrafficPageSettings_TooManyRetentionDigits(t *testing.T) {
	d := newPageSettings(ui.PageTraffic, protocol.TUIPreferences{})
	d.editingRetention = true
	for _, r := range "10000000" {
		d.key(string(r))
	}
	d.key("enter")
	if d.err == "" || !d.editingRetention || d.draftTraffic.RetentionDays != 30 {
		t.Fatalf("overlong input accepted: err=%q days=%d", d.err, d.draftTraffic.RetentionDays)
	}
}
