package traffic

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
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

	first := ansi.Strip(m.overlayDetails(""))
	for _, want := range []string{"browser", "Tokyo", "same.example"} {
		if !strings.Contains(first, want) {
			t.Errorf("first level missing %q", want)
		}
	}
	m.detail.connection = connections.NewSampledDetail(protocol.TrafficConnection{Connection: record})
	frame := ansi.Strip(m.overlayDetails(""))
	for _, label := range []string{"APPLICATION", "ROUTING", "OUTBOUND", "DESTINATION", "Connection ID", "browser-connection"} {
		if !strings.Contains(frame, label) {
			t.Errorf("missing %s", label)
		}
	}
	// Center the same frame inside the padded content pane as the Conns page.
	live := ansi.Strip(connections.NewDetail(record, false).View(m.width, m.height))
	for _, s := range strings.Split(live, "\n") {
		if strings.Contains(s, ui.ConnectionDetailsTitle) {
			for _, l := range strings.Split(frame, "\n") {
				if strings.Contains(l, ui.ConnectionDetailsTitle) {
					if strings.Index(l, "╭") != strings.Index(s, "╭") || ui.VisibleWidth(strings.Split(strings.Split(l, "╭")[1], "╮")[0]) != ui.VisibleWidth(strings.Split(strings.Split(s, "╭")[1], "╮")[0]) {
						t.Errorf("geometry mismatch:\n%s\n%s", s, l)
					}
					return
				}
			}
		}
	}
	t.Fatal("no connection detail header")
}

func TestDetailHintsMatchAvailableActionsAndUsagePrecision(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(110, 30)
	m.detail = &rankDetail{query: protocol.TrafficQuery{Group: "process"}, report: protocol.TrafficReport{Rows: []protocol.TrafficRow{{TrafficBytes: protocol.TrafficBytes{Download: 1 << 50}}}}}
	help := func() string { return ui.RenderHelp(ui.PageTraffic, m.HelpMode()) }
	if strings.Contains(m.FooterHints(), "Enter inspect") || strings.Contains(help(), "inspect a sampled connection") {
		t.Fatal("unavailable inspect advertised")
	}
	if got := ansi.Strip(m.overlayDetails("")); !strings.Contains(got, "1.0 PiB") {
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
