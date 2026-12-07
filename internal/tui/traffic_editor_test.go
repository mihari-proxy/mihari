package tui

import (
	tea "charm.land/bubbletea/v2"
	trafficpage "github.com/mihari-proxy/mihari/internal/tui/pages/traffic"
	"github.com/mihari-proxy/mihari/internal/tui/session"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
	"strings"
	"testing"
)

func TestTrafficEditorResizeAndReconnect(t *testing.T) {
	m := goldenModel(t, ui.PageTraffic, 100, 28)
	m = updateModelKey(t, m, tea.KeyPressMsg{Code: tea.KeyLeft})
	p := m.pages[ui.PageTraffic].(*trafficpage.Model)
	if !p.Editing() || m.inputMode != ui.InputText {
		t.Fatalf("editor not active")
	}
	if footer := p.FooterHints(); !strings.Contains(footer, "Tab field") || !strings.Contains(footer, "Esc cancel") {
		t.Fatalf("editor footer: %s", footer)
	}
	if help := ui.RenderHelp(ui.PageTraffic, p.HelpMode()); !strings.Contains(help, "Custom time range") || !strings.Contains(help, "advance to the end date") {
		t.Fatalf("editor help: %s", help)
	}
	before := p.View()
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 60, Height: 18})
	m = updated.(Model)
	m = updateModelKey(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	// Compare at the original dimensions so responsive framing cannot mask an edit.
	updated, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	m = updated.(Model)
	if p.View() != before {
		t.Error("hidden editor consumed backspace")
	}
	updated, _ = m.Update(sessionEventMsg{Event: session.Event{Kind: session.EventReconnecting}, Open: true})
	m = updated.(Model)
	if p.Editing() || m.inputMode != ui.InputNavigation {
		t.Fatal("reconnect left shell in text mode")
	}
}
