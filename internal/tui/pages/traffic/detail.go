package traffic

import (
	"net"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/tui/pages/connections"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

type rankDetail struct {
	row        protocol.TrafficRow
	query      protocol.TrafficQuery
	report     protocol.TrafficReport
	err        string
	cursor     int
	connection *connections.Detail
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
	q.Points, q.Offset, q.Limit = 1, 0, min(100, max(1, m.height-9))
	m.detail = &rankDetail{row: row, query: q}
	return m.loadDetail()
}
func (m *Model) loadDetail() tea.Cmd {
	m.invalidate()
	m.detail.report = protocol.TrafficReport{}
	m.detail.err = ""
	return m.query(m.detail.query)
}
func (m *Model) detailResult(v response) tea.Cmd {
	d := m.detail
	if v.err != nil {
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
		d.query.Offset, d.cursor = 0, 0
		return m.loadDetail()
	case "enter":
		if d.err != "" {
			return m.loadDetail()
		}
		if d.query.Group == "connection" && d.cursor < len(d.report.Connections) {
			record := d.report.Connections[d.cursor]
			d.connection = connections.NewSampledDetail(record.Connection, record.LastObserved)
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

// OverlayDetails draws each open dialog over its dimmed parent.
func (m *Model) OverlayDetails(background string, width, height int) string {
	d := m.detail
	w := max(8, min(92, width-4))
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
		ui.TruncateVisible(plain(d.row.Label), inner),
		m.theme.Muted.Render(ui.TruncateVisible(displayPeriod(d.query), inner)),
		ui.TruncateVisible("↑ "+ui.FormatBytes(d.row.Upload)+"    ↓ "+ui.FormatBytes(d.row.Download), inner),
		ui.TruncateVisible(ui.RenderControlStrip(m.theme, tabs, tab, true, "  "), inner),
	}
	valueWidth := min(11, max(4, (inner-8)/3))
	nameWidth := max(1, inner-2*valueWidth-6)
	format := func(name, up, down string) string {
		return ui.PadCell(name, nameWidth, ui.AlignLeft) + "  " + ui.PadCell(up, valueWidth, ui.AlignRight) + "  " + ui.PadCell(down, valueWidth, ui.AlignRight)
	}
	title := "Destination"
	if tab > 0 {
		title = groupNames[d.query.Group]
	}
	lines = append(lines, m.theme.Muted.Render("  "+format(title, "Upload", "Download")))
	visible := max(1, height-12)
	lo, hi := ui.VisibleWindow(d.length(), visible, 0, false, d.cursor)
	for i := lo; i < hi; i++ {
		var name string
		var amount protocol.TrafficBytes
		if tab > 0 {
			row := d.report.Rows[i]
			name, amount = row.Label, row.TrafficBytes
		} else {
			v := d.report.Connections[i]
			meta := v.Connection.Metadata
			name = meta.Host
			if name == "" {
				name = meta.DestinationIP
			}
			if name != "" && meta.DestinationPort != "" {
				name = net.JoinHostPort(name, meta.DestinationPort)
			}
			if name == "" {
				name = v.Connection.ID
			}
			amount = v.TrafficBytes
		}
		line := ui.FocusPrefix(i == d.cursor) + format(plain(name), ui.FormatBytes(amount.Upload), ui.FormatBytes(amount.Download))
		if i == d.cursor {
			line = m.theme.RowFocus.Render(line)
		}
		lines = append(lines, line)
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
	frame := ui.RenderBorderedSectionWithBorder(m.theme, groupNames[m.group]+" details", strings.Join(lines, "\n"), w-2, m.theme.ColorAccent)
	base := ui.CenterOverlay(m.theme, background, frame, width, height)
	if d.connection != nil {
		base = ui.CenterOverlay(m.theme, base, d.connection.Panel(min(width-4, 88), max(7, height-6)), width, height)
	}
	return base
}
