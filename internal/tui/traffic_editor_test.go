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

type statsDetailFixture struct{ settingsTestClient }

func (statsDetailFixture) TrafficHistory(_ context.Context, q protocol.TrafficQuery) (protocol.TrafficReport, error) {
	r := protocol.TrafficReport{Count: 1}
	if q.Group == "connection" {
		r.Connections = []protocol.TrafficConnection{{Connection: protocol.Connection{ID: "sample-1", Metadata: protocol.ConnectionMetadata{Host: "example.test"}}}}
	} else {
		r.Rows = []protocol.TrafficRow{{Key: "browser", Label: "browser"}}
	}
	return r, nil
}

func TestStatsDetailsClearContentAndRestoreRanking(t *testing.T) {
	m := goldenModel(t, ui.PageTraffic, 110, 32)
	p := trafficpage.New(&statsDetailFixture{}, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.pages[ui.PageTraffic] = p
	m.resizePages()
	deliver := func(msg tea.Msg) tea.Cmd { v, cmd := m.Update(msg); m = v.(Model); return cmd }
	deliver(p.SetActive(true)())
	m.focus = ui.Focus{Area: ui.FocusContent, Page: ui.PageTraffic}
	p.SetContentFocused(true)
	for range 7 {
		deliver(tea.KeyPressMsg{Code: tea.KeyTab})
	}
	parent := strings.Split(m.View().Content, "\n")
	open := deliver(tea.KeyPressMsg{Code: tea.KeyEnter})
	if open == nil || !p.DetailOpen() {
		t.Fatal("Enter did not open ranking details")
	}
	deliver(open())
	first := m.View().Content
	verifyShell := func(view string) {
		lines := strings.Split(view, "\n")
		if lines[0] != parent[0] {
			t.Fatal("dialog styled status bar")
		}
		railWidth := calculateLayout(m.width, m.height).RailWidth
		// Keep the original escape codes that paint the rail, excluding codes
		// from the right-hand pane that ansi.Cut appends after its final cell.
		railPrefix := func(line string) string {
			for i := range line {
				if ansi.StringWidth(line[:i]) >= railWidth {
					return line[:i]
				}
			}
			return line
		}
		for y := 1; y < len(lines)-1; y++ {
			if railPrefix(lines[y]) != railPrefix(parent[y]) {
				t.Fatalf("dialog changed rail on row %d", y)
			}
		}
		if strings.Contains(lines[len(lines)-1], "38;5;245") && !strings.Contains(parent[len(parent)-1], "38;5;245") {
			t.Fatal("dialog dimmed footer")
		}
	}
	verifyShell(first)
	if view := ansi.Strip(first); strings.Contains(view, "Filters") || strings.Contains(view, "Programs ·") {
		t.Fatalf("ranking still visible behind group details:\n%s", view)
	}
	if !strings.Contains(ansi.Strip(first), "Program details") {
		t.Fatal(ansi.Strip(first))
	}
	deliver(tea.KeyPressMsg{Code: tea.KeyEnter})
	verifyShell(m.View().Content)
	if view := ansi.Strip(m.View().Content); strings.Contains(view, "Program details") || strings.Contains(view, "Filters") || strings.Contains(view, "Programs ·") {
		t.Fatalf("parent still visible behind connection details:\n%s", view)
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "Last observed") || !strings.Contains(view, ui.ConnectionDetailsTitle) {
		t.Fatal(view)
	}
	for _, k := range []tea.KeyPressMsg{{Code: '5', Text: "5"}, {Code: 'f', Mod: tea.ModCtrl}, {Code: tea.KeyF4}} {
		deliver(k)
	}
	if m.active != ui.PageTraffic || m.pageSettings != nil || !p.DetailOpen() {
		t.Fatal("shortcut escaped the dialog")
	}
	deliver(tea.KeyPressMsg{Code: tea.KeyEscape})
	if got := m.View().Content; got != first {
		t.Fatal("closing connection did not restore group details")
	}
	deliver(tea.KeyPressMsg{Code: tea.KeyEscape})
	if p.DetailOpen() || m.focus.Area != ui.FocusContent || !strings.Contains(ansi.Strip(m.View().Content), "Programs") {
		t.Fatal("closing group details lost parent")
	}
}

func TestTrafficDetailLevelsHonorShellQuit(t *testing.T) {
	for _, tc := range []struct {
		level, mode string
	}{{"group", ui.ModeTrafficDetail}, {"connection", ui.ModeDetail}} {
		t.Run(tc.level, func(t *testing.T) {
			m := goldenModel(t, ui.PageTraffic, 110, 32)
			p := trafficpage.New(&statsDetailFixture{}, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
			m.pages[ui.PageTraffic] = p
			m.resizePages()
			deliver := func(msg tea.Msg) tea.Cmd { v, cmd := m.Update(msg); m = v.(Model); return cmd }
			deliver(p.SetActive(true)())
			m.focus = ui.Focus{Area: ui.FocusContent, Page: ui.PageTraffic}
			for range 7 {
				deliver(tea.KeyPressMsg{Code: tea.KeyTab})
			}
			deliver(deliver(tea.KeyPressMsg{Code: tea.KeyEnter})())
			if tc.mode == ui.ModeDetail {
				deliver(tea.KeyPressMsg{Code: tea.KeyEnter})
			}
			if p.HelpMode() != tc.mode {
				t.Fatalf("expected %q before q, got %q", tc.mode, p.HelpMode())
			}
			quit, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
			if !quit.(Model).quitting || cmd == nil {
				t.Fatalf("q trapped in %s", tc.level)
			}
		})
	}
}
