package traffic

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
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
			overlay := func() string { return ansi.Strip(m.OverlayDetails(m.View(), 100, 30)) }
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
