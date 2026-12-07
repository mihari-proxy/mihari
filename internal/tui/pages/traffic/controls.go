package traffic

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

type chipPosition struct {
	x, row, width int
}

func (m *Model) controls() []string {
	lines, _ := m.controlLayout()
	return lines
}

// controlLayout wraps whole chips and records their positions inside the
// Filters frame for keyboard navigation and anchored menus.
func (m *Model) controlLayout() ([]string, [focusSort + 1]chipPosition) {
	lan := "[ ] Include LAN"
	if m.includeLAN {
		lan = "[x] Include LAN"
	}
	if m.saving {
		lan += " …"
	}
	direction := "▼"
	if m.ascending {
		direction = "▲"
	}
	outbound := m.outbound
	if len(outbound) > 0 {
		outbound = strings.ToUpper(outbound[:1]) + outbound[1:]
	}
	items := []string{
		"[Range: " + m.preset + "]",
		lan,
		"[Via: " + outbound + "]",
		"[By: " + groupNames[m.group] + "]",
		"[Sort: " + sortNames[m.sort] + " " + direction + "]",
	}
	width := max(1, m.width-4)
	const gap = "  "
	var lines []string
	var positions [focusSort + 1]chipPosition
	for start := 0; start < len(items); {
		items[start] = ui.TruncateVisible(items[start], width)
		used := ui.VisibleWidth(items[start])
		end := start + 1
		for end < len(items) {
			next := len(gap) + ui.VisibleWidth(items[end])
			if used+next > width {
				break
			}
			used += next
			end++
		}
		x := 0
		for i := start; i < end; i++ {
			w := ui.VisibleWidth(items[i])
			positions[i] = chipPosition{x: x, row: len(lines), width: w}
			x += w + len(gap)
		}
		lines = append(lines, ui.RenderControlStrip(m.theme, items[start:end], m.focus-start, m.focused && m.focus <= focusSort, gap))
		start = end
	}
	return lines, positions
}

// verticalControl picks the chip whose center is closest on the adjacent row.
func (m *Model) verticalControl(step int) int {
	_, chips := m.controlLayout()
	current := chips[m.focus]
	next := m.focus
	if step > 0 {
		next = focusSearch
	}
	bestDistance := m.width*2 + 1
	for i, target := range chips {
		if target.row != current.row+step {
			continue
		}
		distance := 2*(target.x-current.x) + target.width - current.width
		if distance < 0 {
			distance = -distance
		}
		if distance < bestDistance {
			next, bestDistance = i, distance
		}
	}
	return next
}

// RangeDialog renders the date editor foreground for the shell's centered overlay.
func (m *Model) RangeDialog(width int) string {
	width = max(1, min(width, 50))
	lines := []string{m.theme.Muted.Render("Local time · YYYY-MM-DD HH:MM")}
	for i, label := range []string{"From", "To"} {
		value := m.fields[i]
		active := i == m.field
		if active {
			runes := []rune(value)
			at := ui.ClampSearchCursor(value, m.cursor)
			value = string(runes[:at]) + "│" + string(runes[at:])
		}
		line := ui.FocusPrefix(active) + ui.PadCell(label, 4, ui.AlignLeft) + "  " + plain(value)
		if active {
			line = m.theme.RowFocus.Render(line)
		}
		lines = append(lines, line)
	}
	if m.formError != "" {
		lines = append(lines, m.theme.Danger.Render(ansi.Wrap(plain(m.formError), max(1, width-4), "")))
	}
	confirm := "Enter next field"
	if m.field == 1 {
		confirm = "Enter apply"
	}
	lines = append(lines, m.theme.Muted.Render(confirm+"  ·  Esc cancel"))
	dialog := ui.RenderBorderedSectionWithBorder(m.theme, "Custom time range", strings.Join(lines, "\n"), width-2, m.theme.ColorAccent)
	if width < 10 {
		rows := strings.Split(dialog, "\n")
		for i, row := range rows {
			rows[i] = ui.TruncateVisible(row, width)
		}
		return strings.Join(rows, "\n")
	}
	return dialog
}
