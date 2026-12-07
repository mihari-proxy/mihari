package tui

import (
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
	"strings"
	"testing"
)

func TestTrafficPageSettingsEditAndConfirm(t *testing.T) {
	cfg := protocol.DefaultTrafficPreferences()
	d := newPageSettings(ui.PageTraffic, protocol.TUIPreferences{Traffic: &cfg})
	if !strings.Contains(d.view(110, 38), "Retention (days)") {
		t.Fatal("missing retention control")
	}
	d.key("down")
	d.key("space")
	d.key("down")
	d.key("right")
	d.key("down")
	d.key("enter")
	d.key("7")
	d.key("enter")
	if action := d.key("ctrl+s"); action != ModalNone || !strings.Contains(d.view(100, 30), "older than 7 days") {
		t.Fatalf("missing confirmation: %s", d.view(100, 30))
	}
	if action := d.key("esc"); action != ModalNone {
		t.Fatal("escape should return to draft")
	}
	d.key("ctrl+s")
	if d.key("enter") != ModalConfirm {
		t.Fatal("save confirmation not accepted")
	}
}
