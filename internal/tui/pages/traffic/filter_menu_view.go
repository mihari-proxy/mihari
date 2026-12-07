package traffic

import (
	"strings"

	lipgloss "charm.land/lipgloss/v2"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

// overlayFilterMenu anchors the popup to the chip's actual wrapped position.
// Prefer opening below the chip, then above it, and window the options when
// neither side fits the entire menu.
func (m *Model) overlayFilterMenu(page string, firstChipY int) string {
	if len(m.menu.options) == 0 || m.width < 1 || m.height < 1 {
		return page
	}
	_, chips := m.controlLayout()
	chip := chips[m.focus]
	y := min(firstChipY+chip.row, m.height-1)
	below := m.height - y - 1
	above := below < len(m.menu.options)+2 && y > below
	room := below
	if above {
		room = y
	}
	width := 0
	for _, option := range m.menu.options {
		width = max(width, ui.VisibleWidth(option.label))
	}
	width = min(m.width, width+6) // Two border cells, cursor, and current-choice mark.
	framed := room >= 3 && width >= 8
	rows := max(1, room)
	bodyWidth := width
	if framed {
		rows -= 2
		bodyWidth -= 2
	}
	start, end := ui.VisibleWindow(len(m.menu.options), rows, 0, false, m.menu.cursor)
	var lines []string
	current := m.filterValue()
	for i := start; i < end; i++ {
		option := m.menu.options[i]
		tick := "  "
		if option.value == current {
			tick = m.theme.Success.Render(" ✓")
		}
		line := ui.FocusPrefix(i == m.menu.cursor) + ui.PadCell(option.label, max(1, bodyWidth-4), ui.AlignLeft) + tick
		if i == m.menu.cursor {
			line = ui.ApplyFocusStyle(line, m.theme.RowFocus)
		}
		lines = append(lines, ui.TruncateVisible(line, bodyWidth))
	}
	popup := strings.Join(lines, "\n")
	if framed {
		popup = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(m.theme.ColorAccent).Render(popup)
	}
	x := min(2+chip.x, max(0, m.width-width))
	if above {
		y -= lipgloss.Height(popup)
	} else {
		y = min(y+1, m.height-1)
	}
	return lipgloss.NewCompositor(lipgloss.NewLayer(page), lipgloss.NewLayer(popup).X(x).Y(max(0, y)).Z(1)).Render()
}
