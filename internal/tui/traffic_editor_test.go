package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	trafficpage "github.com/mihari-proxy/mihari/internal/tui/pages/traffic"
	"github.com/mihari-proxy/mihari/internal/tui/session"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

func TestTrafficEditorResizeAndReconnect(t *testing.T) {
	m := goldenModel(t, ui.PageTraffic, 100, 28)
	m = updateModelKey(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	for range 7 {
		m = updateModelKey(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
	}
	m = updateModelKey(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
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
	before := m.View().Content
	lines := strings.Split(before, "\n")
	if !strings.Contains(ansi.Strip(before), "Custom time range") || !strings.Contains(ansi.Strip(before), "Programs") || !strings.Contains(ansi.Strip(before), "Stats") {
		t.Fatalf("date dialog lost the parent Stats screen:\n%s", ansi.Strip(before))
	}
	if !strings.Contains(lines[0], "38;5;245") || strings.Contains(lines[0], "38;5;63") {
		t.Fatal("background status bar retained its normal accent")
	}
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 60, Height: 18})
	m = updated.(Model)
	m = updateModelKey(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	// Compare at the original dimensions so responsive framing cannot mask an edit.
	updated, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	m = updated.(Model)
	if m.View().Content != before {
		t.Error("hidden editor consumed backspace")
	}
	updated, _ = m.Update(sessionEventMsg{Event: session.Event{Kind: session.EventReconnecting}, Open: true})
	m = updated.(Model)
	if p.Editing() || m.inputMode != ui.InputNavigation {
		t.Fatal("reconnect left shell in text mode")
	}
}

type unavailableStatsClient struct {
	settingsTestClient
	err error
}

func (c *unavailableStatsClient) TrafficHistory(context.Context, protocol.TrafficQuery) (protocol.TrafficReport, error) {
	return protocol.TrafficReport{}, c.err
}

func TestStatsRefreshErrorOpensFullDetailInF2(t *testing.T) {
	m := goldenModel(t, ui.PageTraffic, 72, 22)
	detail := strings.Repeat("history query failed ", 12) + "end of diagnostic"
	p := trafficpage.New(&unavailableStatsClient{err: errors.New(detail)}, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.pages[ui.PageTraffic] = p
	m.resizePages()
	next, _ := m.Update(p.SetActive(true)())
	m = next.(Model)
	m = updateModelKey(t, m, tea.KeyPressMsg{Code: tea.KeyF2})
	if !m.diagnosticWindow.open || m.diagnosticWindow.pinned.Detail != detail {
		t.Fatalf("F2 lost the original Stats failure: %+v", m.diagnosticWindow.pinned)
	}
}

func TestStatsFilterMenuOwnsShellShortcuts(t *testing.T) {
	m := goldenModel(t, ui.PageTraffic, 100, 28)
	m = updateModelKey(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	for _, key := range []tea.KeyPressMsg{{Code: '5', Text: "5"}, {Code: 'q', Text: "q"}, {Code: 'f', Mod: tea.ModCtrl}, {Code: tea.KeyF4}} {
		m = updateModelKey(t, m, key)
		if m.active != ui.PageTraffic || m.quitting || m.pageSettings != nil || m.pages[ui.PageTraffic].(ui.HelpModeProvider).HelpMode() != ui.ModeTrafficFilter {
			t.Fatal("global shortcut escaped the filter menu")
		}
	}
	m = updateModelKey(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.inputMode != ui.InputNavigation || m.pages[ui.PageTraffic].(ui.HelpModeProvider).HelpMode() != "" {
		t.Fatal("Esc did not restore Stats navigation")
	}
}
