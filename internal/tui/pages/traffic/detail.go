package traffic

import (
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"
	controlclient "github.com/mihari-proxy/mihari/internal/control/client"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/traffic/usagefmt"
	"github.com/mihari-proxy/mihari/internal/tui/pages/connections"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

type rankDetail struct {
	row             protocol.TrafficRow
	query           protocol.TrafficQuery
	report          protocol.TrafficReport
	err             string
	cursor          int
	connectionLimit int // Remember a reduced page size only for sampled connections.
	connection      *connections.Detail
}

// DetailOpen reports whether a ranking detail owns the keyboard.
func (m *Model) DetailOpen() bool { return m.detail != nil }

func (m *Model) drill() tea.Cmd {
	if !m.loaded || m.row >= len(m.report.Rows) || m.client == nil {
		return nil
	}
	m.remember()
	row := m.report.Rows[m.row]
	q := m.reportedQuery
	q.Filters = map[string]string{m.group: row.Key}
	q.Group, q.Sort, q.Ascending, q.Search = "connection", "total", false, ""
	q.Points, q.Offset, q.Limit = 1, 0, m.detailPageSize()
	m.detail = &rankDetail{row: row, query: q}
	return m.loadDetail()
}
func (m *Model) detailPageSize() int { return min(100, max(1, m.height-9)) }

func (m *Model) loadDetail() tea.Cmd {
	m.invalidate()
	m.detail.report = protocol.TrafficReport{}
	m.detail.err = ""
	return m.query(m.detail.query)
}
func (m *Model) detailResult(v response) tea.Cmd {
	d := m.detail
	if v.err != nil {
		if d.query.Group == "connection" && d.query.Limit > 1 && errors.Is(v.err, controlclient.ErrTrafficPageTooLarge) {
			rank := d.query.Offset + d.cursor
			d.query.Limit = max(1, d.query.Limit/2)
			d.connectionLimit = d.query.Limit
			d.cursor = rank % d.query.Limit
			d.query.Offset = rank - d.cursor
			return m.loadDetail()
		}
		d.err = v.err.Error()
		return nil
	}
	d.report = v.report
	if d.query.Offset > 0 && d.query.Offset >= v.report.Count {
		d.query.Offset = max(0, (v.report.Count-1)/d.query.Limit*d.query.Limit)
		d.cursor = 0
		return m.loadDetail()
	}
	d.cursor = min(d.cursor, max(0, d.length()-1))
	return nil
}

func (d *rankDetail) length() int {
	if d.query.Group != "connection" {
		return len(d.report.Rows)
	}
	return len(d.report.Connections)
}

func (m *Model) detailKey(msg tea.Msg) tea.Cmd {
	d := m.detail
	if d.connection != nil {
		if d.connection.Update(msg) {
			m.invalidate()
			d.connection = nil
		}
		return nil
	}
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return nil
	}
	switch k.String() {
	case "esc":
		m.detail = nil
		return m.load(false)
	case "tab", "shift+tab", "left", "right":
		groups := m.detailGroups()
		step := 1
		if k.String() == "left" || k.String() == "shift+tab" {
			step = -1
		}
		for i, group := range groups {
			if d.query.Group == group {
				d.query.Group = groups[(i+step+len(groups))%len(groups)]
				break
			}
		}
		d.query.Limit = m.detailPageSize()
		if d.query.Group == "connection" && d.connectionLimit > 0 {
			d.query.Limit = min(d.query.Limit, d.connectionLimit)
		}
		d.query.Offset, d.cursor = 0, 0
		return m.loadDetail()
	case "enter":
		if d.err != "" {
			return m.loadDetail()
		}
		if d.query.Group == "connection" && d.cursor < len(d.report.Connections) {
			record := d.report.Connections[d.cursor]
			d.connection = connections.NewSampledDetail(record)
			return m.lookupDetailGeoIP(d.connection)
		}
	case "up", "down", "pgup", "pgdown":
		if d.length() == 0 {
			return nil
		}
		rank := d.query.Offset + d.cursor
		step := 1
		if k.String() == "pgup" || k.String() == "pgdown" {
			step = d.query.Limit
		}
		if k.String() == "up" || k.String() == "pgup" {
			step = -step
		}
		rank = min(max(0, rank+step), d.report.Count-1)
		offset := rank / d.query.Limit * d.query.Limit
		d.cursor = rank - offset
		if offset != d.query.Offset {
			d.query.Offset = offset
			return m.loadDetail()
		}
	}
	return nil
}

func (m *Model) detailGroups() []string {
	if m.group == "program" {
		return []string{"connection", "process", "node"}
	}
	if m.group == "node" {
		return []string{"connection", "process", "program"}
	}
	return []string{"connection", "process", "program", "node"}
}

// overlayDetails clips both dialog layers to the Stats content pane.
func (m *Model) overlayDetails(background string) string {
	d := m.detail
	w := max(8, m.width-2)
	inner := w - 4
	tabs := []string{}
	tab := 0
	for i, group := range m.detailGroups() {
		label := rankingTitles[group]
		if group == "connection" {
			label = "Connections"
		}
		tabs = append(tabs, label)
		if d.query.Group == group {
			tab = i
		}
	}
	lines := []string{
		m.theme.Title.Render(rankingLabel(m.group, d.row.Label, inner)),
		m.theme.Muted.Render(ui.TruncateVisible(displayPeriod(d.query), inner)),
		ui.TruncateVisible(m.theme.Success.Render("↑ "+usagefmt.Amount(uint64(max(0, d.row.Upload))))+"   "+m.theme.Info.Render("↓ "+usagefmt.Amount(uint64(max(0, d.row.Download)))), inner),
		ui.TruncateVisible(ui.RenderControlStrip(m.theme, tabs, tab, true, "  "), inner),
	}
	columns, widths := detailColumns(d.query.Group, inner-2)
	header, rule := ui.RenderHeaderRow(m.theme, columns, widths, 2, -1, false)
	lines = append(lines, "  "+header, "  "+rule)
	visible := max(1, m.height-9)
	lo, hi := ui.VisibleWindow(d.length(), visible, 0, false, d.cursor)
	for i := lo; i < hi; i++ {
		lines = append(lines, m.detailRow(i, columns, widths))
	}
	if d.length() == 0 {
		message := "No sampled connections in this range"
		if tab > 0 {
			message = "No matching usage in this range"
		}
		switch {
		case d.err != "":
			message = plain(d.err) + " · Enter retry"
		case m.loading:
			message = "Loading…"
		}
		lines = append(lines, ui.TruncateVisible(message, inner))
	}
	position := ui.FormatPositionIndicator(d.length() > 0, d.query.Offset+d.cursor+1, d.report.Count)
	hints := "  ·  Tab view"
	if tab == 0 && d.length() > 0 {
		hints += "  ·  Enter inspect"
	}
	lines = append(lines, m.theme.Muted.Render(ui.TruncateVisible(position+hints+"  ·  Esc back", inner)))
	frame := ui.RenderBorderedSection(m.theme, groupNames[m.group]+" details", strings.Join(lines, "\n"), w-2)
	base := ui.CenterOverlay(m.theme, background, frame, m.width, m.height)
	if d.connection != nil {
		base = ui.CenterOverlay(m.theme, base, d.connection.Panel(m.width, m.height), m.width, m.height)
	}
	return base
}
