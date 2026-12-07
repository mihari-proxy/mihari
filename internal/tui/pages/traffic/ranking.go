package traffic

import (
	"fmt"
	"strings"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/traffic/usagefmt"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

var rankingTitles = map[string]string{
	"program": "Programs", "node": "Proxy nodes", "source": "Sources",
	"egress": "Configured egress", "process": "Process instances",
}

// rankingCapacity reserves the same rows for painting and paging. The normal
// layout has two borders, a header, a separator and a position indicator.
func rankingCapacity(height int) int {
	switch {
	case height >= 6:
		return height - 5
	case height >= 3:
		return 1 // Keep one item; the position moves into the frame title.
	default:
		return max(1, height-1) // Compact header and rows.
	}
}

// ranking keeps the selected item visible even when report notices consume
// more vertical space than was available when requesting this page.
func (m *Model) ranking(height int) string {
	if height <= 0 {
		return ""
	}
	onRow := m.focus == focusRows && m.row >= 0 && m.row < len(m.report.Rows)
	position := "—"
	if !m.rankingPending {
		position = ui.FormatPositionIndicator(onRow, m.offset+m.row+1, m.report.Count)
	}
	framed := height >= 3 && m.width >= 12
	width := m.width
	if framed {
		width = ui.SectionTextWidth(m.width - 2)
	} else if height <= 2 {
		width = max(1, width-ui.VisibleWidth(position)-1)
	}
	cols, widths, gap := m.rankingColumns(width)
	headerFocus := -1
	if m.focus == focusHeader {
		headerFocus = m.column
	}
	header, rule := ui.RenderHeaderRow(m.theme, cols, widths, gap, headerFocus, m.focused)
	var lines []string
	if !framed || height >= 4 || m.focus == focusHeader {
		lines = append(lines, "  "+header)
	}
	if framed && height >= 5 {
		lines = append(lines, "  "+rule)
	}
	capacity := rankingCapacity(height)
	start, end := m.rankingWindow(capacity)
	for i := start; i < end; i++ {
		lines = append(lines, m.rankingRow(m.report.Rows[i], widths, gap, m.focus == focusRows && i == m.row))
	}
	if len(m.report.Rows) == 0 {
		empty := "No matching usage"
		switch {
		case m.rankingPending && m.err != "":
			empty = "Search unavailable"
		case m.rankingPending:
			empty = "Searching…"
		case !m.loaded:
			empty = "—"
		}
		lines = append(lines, m.theme.Muted.Render(empty))
	}
	if !framed {
		if height == 1 && m.focus != focusHeader {
			return ui.TruncateVisible(position+" "+lines[1], m.width)
		}
		for i := range lines {
			lines[i] = ui.TruncateVisible(lines[i], width)
			if height <= 2 {
				prefix := strings.Repeat(" ", ui.VisibleWidth(position))
				if i == 0 {
					prefix = position
				}
				lines[i] = ui.TruncateVisible(prefix+" "+lines[i], m.width)
			}
		}
		return strings.Join(lines[:min(len(lines), height)], "\n")
	}
	title := rankingTitles[m.group]
	if height < 6 {
		title += " · " + position
	} else if !m.rankingPending {
		title = fmt.Sprintf("%s · %d", title, m.report.Count)
	}
	// An empty-state message occupies a row just like an item.
	// Pad once with blank lines; the shared section paints the side borders.
	if height == 3 && m.focus == focusHeader {
		lines = lines[:1]
	}
	body := strings.Join(lines, "\n") + strings.Repeat("\n", max(0, capacity-max(1, end-start)))
	list := ui.RenderBorderedSection(m.theme, title, body, m.width-2)
	if height < 6 {
		return list
	}
	indicator := m.theme.Muted.Render(position)
	return list + "\n" + ui.PadCell(indicator, m.width-2, ui.AlignRight)
}

// rankingWindow is shared by painting and paging when notices shrink a
// previously fetched page.
func (m *Model) rankingWindow(capacity int) (int, int) {
	focusRow := 0
	if m.focus == focusRows {
		focusRow = m.row
	}
	return ui.VisibleWindow(len(m.report.Rows), capacity, 0, false, focusRow)
}

func (m *Model) rankingColumns(width int) ([]ui.TableColumn, []int, int) {
	gap, amountWidth := 2, 10
	titles := []string{groupNames[m.group], "Upload", "Download", "Total"}
	if width < 64 {
		gap = 1
	}
	if width < 48 {
		amountWidth = min(amountWidth, max(1, (width-10)/3))
		titles[1], titles[2] = "Up", "Down"
	}
	cols := make([]ui.TableColumn, len(columns))
	for i, key := range columns {
		cols[i] = ui.TableColumn{ID: key, Title: titles[i], Align: ui.AlignRight, MinWidth: amountWidth}
	}
	cols[0].Align, cols[0].MinWidth, cols[0].Flex = ui.AlignLeft, 1, 1
	widths := ui.FitColumnWidths(cols, width-2, gap)
	if ui.VisibleWidth(cols[0].Title)+2 > widths[0] {
		switch m.group {
		case "process":
			cols[0].Title = "Process"
		case "egress":
			cols[0].Title = "Egress"
		}
	}
	for i := range cols {
		if cols[i].ID == m.sort {
			direction := " ▼"
			if m.ascending {
				direction = " ▲"
			}
			cols[i].Title = ui.TruncateVisible(cols[i].Title, widths[i]-2) + direction
		}
	}
	return cols, widths, gap
}

func (m *Model) rankingRow(r protocol.TrafficRow, widths []int, gap int, selected bool) string {
	label := rankingLabel(m.group, r.Label, widths[0])
	upload, download := uint64(max(0, r.Upload)), uint64(max(0, r.Download))
	cells := []string{
		ui.PadCell(label, widths[0], ui.AlignLeft),
		m.theme.Success.Render(ui.PadCell(usagefmt.Amount(upload), widths[1], ui.AlignRight)),
		m.theme.Info.Render(ui.PadCell(usagefmt.Amount(download), widths[2], ui.AlignRight)),
		ui.PadCell(usagefmt.Amount(upload+download), widths[3], ui.AlignRight),
	}
	line := ui.FocusPrefix(selected) + ui.JoinCells(cells, gap)
	if selected && m.focused {
		return ui.ApplyFocusStyle(line, m.theme.RowFocus)
	}
	return line
}

func rankingLabel(group, raw string, width int) string {
	label := plain(raw)
	if group == "program" && ui.VisibleWidth(label) > width {
		// History can contain paths from either platform. Keep the executable
		// name readable even if a wide directory character crosses the cut.
		if sep := strings.LastIndexAny(label, `/\`); sep >= 0 && sep < len(label)-1 {
			name := label[sep+1:]
			if ui.VisibleWidth(name)+2 <= width {
				name = "…" + label[sep:sep+1] + name
			}
			label = name
		}
	}
	return ui.TruncateVisible(label, width)
}
