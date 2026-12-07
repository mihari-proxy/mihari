package traffic

import (
	"fmt"
	"strings"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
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
	case height == 5:
		return 1 // Keep the frame and one item; omit the indicator.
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
	framed := height >= 5 && m.width >= 12
	width := m.width
	if framed {
		width = ui.SectionTextWidth(m.width - 2)
	}
	cols, widths, gap := m.rankingColumns(width)
	headerFocus := -1
	if m.focus == focusHeader {
		headerFocus = m.column
	}
	header, rule := ui.RenderHeaderRow(m.theme, cols, widths, gap, headerFocus, m.focused)
	lines := []string{"  " + header}
	if framed {
		lines = append(lines, "  "+rule)
	}
	focusRow := 0
	if m.focus == focusRows {
		focusRow = m.row
	}
	capacity := rankingCapacity(height)
	start, end := ui.VisibleWindow(len(m.report.Rows), capacity, 0, false, focusRow)
	for i := start; i < end; i++ {
		lines = append(lines, m.rankingRow(m.report.Rows[i], widths, gap, m.focus == focusRows && i == m.row))
	}
	if len(m.report.Rows) == 0 {
		empty := "No matching usage"
		if !m.loaded {
			empty = "—"
		}
		lines = append(lines, m.theme.Muted.Render(empty))
	}
	if !framed {
		if height == 1 && m.focus != focusHeader {
			return ui.TruncateVisible(lines[1], width)
		}
		for i := range lines {
			lines[i] = ui.TruncateVisible(lines[i], width)
		}
		return strings.Join(lines[:min(len(lines), height)], "\n")
	}
	title := fmt.Sprintf("%s · %d", rankingTitles[m.group], m.report.Count)
	// An empty-state message occupies a row just like an item.
	// Pad once with blank lines; the shared section paints the side borders.
	body := strings.Join(lines, "\n") + strings.Repeat("\n", max(0, capacity-max(1, end-start)))
	list := ui.RenderBorderedSection(m.theme, title, body, m.width-2)
	if height < 6 {
		return list
	}
	onRow := m.focus == focusRows && m.row >= 0 && m.row < len(m.report.Rows)
	indicator := m.theme.Muted.Render(ui.FormatPositionIndicator(onRow, m.offset+m.row+1, m.report.Count))
	return list + "\n" + ui.PadCell(indicator, m.width-2, ui.AlignRight)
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
		m.theme.Success.Render(ui.PadCell(rankingAmount(upload), widths[1], ui.AlignRight)),
		m.theme.Info.Render(ui.PadCell(rankingAmount(download), widths[2], ui.AlignRight)),
		ui.PadCell(rankingAmount(upload+download), widths[3], ui.AlignRight),
	}
	line := ui.FocusPrefix(selected) + ui.JoinCells(cells, gap)
	if selected && m.focused {
		return ui.ApplyFocusStyle(line, m.theme.RowFocus)
	}
	return line
}

// The two non-negative signed counters fit in uint64 when added. Use higher
// IEC units for long histories so the value and unit fit in the same cell.
func rankingAmount(bytes uint64) string {
	const pib = 1 << 50
	const eib = 1 << 60
	switch {
	case bytes >= eib:
		return fmt.Sprintf("%.1f EiB", float64(bytes)/eib)
	case bytes >= pib:
		return fmt.Sprintf("%.1f PiB", float64(bytes)/pib)
	default:
		return ui.FormatBytes(int64(bytes))
	}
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
