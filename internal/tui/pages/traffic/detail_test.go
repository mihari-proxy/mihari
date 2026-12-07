package traffic

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	lipgloss "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	controlclient "github.com/mihari-proxy/mihari/internal/control/client"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/tui/pages/connections"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

func TestSampledConnectionOverlayRestoresEachParent(t *testing.T) {
	for _, group := range groups {
		t.Run(group, func(t *testing.T) {
			c := new(exampleClient)
			m := New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
			m.group = group
			m.SetSize(100, 30)
			m.Update(m.SetActive(true)())
			m.focus = focusRows
			press := func(code rune) tea.Cmd { _, cmd := m.Update(tea.KeyPressMsg{Code: code}); return cmd }
			response := press(tea.KeyEnter)().(response)
			at := time.Date(2026, 12, 7, 12, 30, 0, 0, time.Local)
			response.report.Count = 1
			response.report.Connections = []protocol.TrafficConnection{{LastObserved: at, Connection: protocol.Connection{ID: "connection-1", Download: 8192, Metadata: protocol.ConnectionMetadata{Host: "test.example", DestinationPort: "443"}}, TrafficBytes: protocol.TrafficBytes{Download: 2048}}}
			m.Update(response)
			overlay := func() string { return ansi.Strip(m.View()) }
			if got := overlay(); !strings.Contains(got, "test.example:443") || !strings.Contains(got, "2.0 KiB") || !strings.Contains(got, groupNames[group]+" details") {
				t.Fatal(got)
			}
			if _, accepted := m.FocusSearch(); accepted {
				t.Fatal("search escaped detail")
			}
			press(tea.KeyEnter)
			if got := overlay(); !strings.Contains(got, "Last observed") || !strings.Contains(got, "8.0 KiB") || !strings.Contains(got, "test.example:443") {
				t.Fatal(got)
			}
			press(tea.KeyEscape)
			if m.detail.connection != nil || !strings.Contains(overlay(), "test.example:443") {
				t.Fatal("failed to return to the same connection")
			}
			m.SetSize(76, 22)
			for _, tab := range m.detailGroups()[1:] {
				cmd := press(tea.KeyTab)
				m.Update(cmd())
				q := c.queries[len(c.queries)-1]
				if q.Group != tab || q.Filters[group] != group+"-key" || q.From != m.reportedQuery.From {
					t.Fatal(q)
				}
			}
			cmd := press(tea.KeyEscape)
			m.Update(cmd())
			if m.DetailOpen() || m.group != group || m.focus != focusRows || m.selected != group+"-key" || m.reportedQuery.Limit != m.pageLimit() {
				t.Fatal("lost resized parent ranking")
			}
		})
	}
}

func TestDetailPagingIgnoresEarlierTabAndOwner(t *testing.T) {
	c := new(exampleClient)
	m := New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.SetSize(90, 22)
	m.Update(m.SetActive(true)())
	m.focus = focusRows
	press := func(code rune) tea.Cmd { _, cmd := m.Update(tea.KeyPressMsg{Code: code}); return cmd }
	initial := press(tea.KeyEnter)().(response)
	initial.report.Count = 60
	initial.report.Connections = make([]protocol.TrafficConnection, m.detail.query.Limit)
	m.Update(initial)
	pending := press(tea.KeyPgDown)()
	if m.detail.query.Offset != m.detail.query.Limit {
		t.Fatal("no second page")
	}
	current := press(tea.KeyTab)()
	m.Update(pending)
	if !m.loading || m.detail.length() != 0 {
		t.Fatal("stale page appeared")
	}
	m.Update(current)
	if m.detail.query.Offset != 0 || m.detail.length() != 1 || m.detail.query.Group != "process" {
		t.Fatal("tab did not reset to the process breakdown")
	}
	m.ResetOwner()
	m.Update(pending)
	if m.DetailOpen() || m.HelpMode() == ui.ModeDetail {
		t.Fatal("old detail survived new owner")
	}
}

func TestHistoricalDetailSharesConnsPaneGeometry(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(116, 54)
	record := protocol.Connection{ID: "browser-connection", Upload: 123, Metadata: protocol.ConnectionMetadata{Host: "same.example", Process: "browser", ProcessPath: "/bin/browser"}, Chains: []string{"Tokyo"}, Rule: "MATCH"}
	m.detail = &rankDetail{query: protocol.TrafficQuery{Group: "connection"}, report: protocol.TrafficReport{Count: 1, Connections: []protocol.TrafficConnection{{Connection: record}}}}

	first := ansi.Strip(m.View())
	for _, want := range []string{"browser", "Tokyo", "same.example"} {
		if !strings.Contains(first, want) {
			t.Errorf("first level missing %q", want)
		}
	}
	m.detail.connection = connections.NewSampledDetail(protocol.TrafficConnection{Connection: record})
	frame := ansi.Strip(m.View())
	for _, label := range []string{"APPLICATION", "ROUTING", "OUTBOUND", "DESTINATION", "Connection ID", "browser-connection"} {
		if !strings.Contains(frame, label) {
			t.Errorf("missing %s", label)
		}
	}
	// Center the same frame inside the padded content pane as the Conns page.
	live := ansi.Strip(connections.NewDetail(record, false).View(m.width, m.height))
	headerBounds := func(view string) (int, int) {
		t.Helper()
		for _, line := range strings.Split(view, "\n") {
			if strings.Contains(line, ui.ConnectionDetailsTitle) {
				start, _, _ := strings.Cut(line, "╭")
				beforeEnd, _, _ := strings.Cut(line, "╮")
				return ui.VisibleWidth(start), ui.VisibleWidth(beforeEnd)
			}
		}
		t.Fatal("missing connection detail header")
		return 0, 0
	}
	left, right := headerBounds(frame)
	wantLeft, wantRight := headerBounds(live)
	if left != wantLeft || right != wantRight {
		t.Errorf("historical frame spans %d–%d, Conns spans %d–%d", left, right, wantLeft, wantRight)
	}
}

func TestDetailHintsMatchAvailableActionsAndUsagePrecision(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(110, 30)
	m.detail = &rankDetail{query: protocol.TrafficQuery{Group: "process"}, report: protocol.TrafficReport{Rows: []protocol.TrafficRow{{TrafficBytes: protocol.TrafficBytes{Download: 1 << 50}}}}}
	help := func() string { return ui.RenderHelp(ui.PageTraffic, m.HelpMode()) }
	if strings.Contains(m.FooterHints(), "Enter inspect") || strings.Contains(help(), "inspect a sampled connection") {
		t.Fatal("unavailable inspect advertised")
	}
	if got := ansi.Strip(m.View()); !strings.Contains(got, "1.0 PiB") {
		t.Fatal(got)
	}
	m.detail.query.Group = "connection"
	m.detail.report.Connections = []protocol.TrafficConnection{{}}
	if !strings.Contains(m.FooterHints(), "Enter inspect") || !strings.Contains(help(), "inspect a sampled connection") {
		t.Fatal("missing available action")
	}
	m.detail.connection = connections.NewSampledDetail(protocol.TrafficConnection{})
	if !strings.Contains(m.FooterHints(), "↑/↓ scroll") || !strings.Contains(help(), "scroll") {
		t.Fatal("missing scrolling hint")
	}
}

func TestUsageConnectionRowShowsRulePayloadAndProxyChain(t *testing.T) {
	m := New(nil, nil)
	conn := protocol.Connection{Rule: "Domain", RulePay: "example.test", Chains: []string{"🇯🇵 Tokyo", "Proxies"}}
	m.detail = &rankDetail{query: protocol.TrafficQuery{Group: "connection"}, report: protocol.TrafficReport{Connections: []protocol.TrafficConnection{{Connection: conn}}}}
	line := ansi.Strip(m.detailRow(0, []ui.TableColumn{{ID: "chain"}, {ID: "rule"}}, []int{32, 32}))
	for _, value := range []string{ui.DisplayProxyName("🇯🇵 Tokyo → Proxies"), "Domain example.test"} {
		if !strings.Contains(line, value) {
			t.Errorf("row %q is missing %q", line, value)
		}
	}
}

func TestGroupDetailsUseConnsSectionBorder(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(88, 28)
	m.detail = &rankDetail{query: protocol.TrafficQuery{Group: "connection"}}
	header := func(view string) string {
		t.Helper()
		for _, line := range strings.Split(view, "\n") {
			if strings.Contains(ansi.Strip(line), "Program details") {
				return line
			}
		}
		t.Fatal("missing group detail header")
		return ""
	}
	frame := ui.RenderBorderedSection(m.theme, "Program details", "", m.width-4)
	want := header(lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, frame))
	if got := header(m.View()); got != want {
		t.Fatalf("detail frame must use the Conns border and title colors:\ngot %q\nwant %q", got, want)
	}
}

func TestOversizedConnectionPagesShrinkWithoutLosingRank(t *testing.T) {
	c := new(exampleClient)
	m := New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.SetSize(90, 32)
	m.active = true
	m.detail = &rankDetail{query: protocol.TrafficQuery{Group: "connection", Offset: 72, Limit: 9}, cursor: 7}
	for _, wantLimit := range []int{4, 2, 1} {
		_, cmd := m.Update(response{generation: m.generation, err: controlclient.ErrTrafficPageTooLarge})
		if cmd == nil || m.detail.query.Limit != wantLimit || m.detail.query.Offset+m.detail.cursor != 79 {
			t.Fatalf("lost selected connection: %+v", m.detail)
		}
		cmd()
	}
	_, cmd := m.Update(response{generation: m.generation, err: controlclient.ErrTrafficPageTooLarge})
	if cmd != nil || m.loading || m.detail.err == "" {
		t.Fatal("single record triggered another automatic query")
	}
	// A large Connections page must not reduce the page size for small aggregate rows.
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.detail.query.Group != "process" || m.detail.query.Limit != 23 {
		t.Fatalf("process page inherited the oversized-connection limit: %+v", m.detail.query)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	if m.detail.query.Limit != 1 {
		t.Fatalf("lost the working connection page size: %+v", m.detail.query)
	}
}
