package traffic

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

// controls wraps the Conns control strip at whole controls inside the section.
func (m *Model) controls() []string {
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
		lines = append(lines, ui.RenderControlStrip(m.theme, items[start:end], m.focus-start, m.focused && m.focus <= focusSort, gap))
		start = end
	}
	return lines
}

func (m *Model) rangeForm() string {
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
		lines = append(lines, m.theme.Danger.Render(ansi.Wrap(plain(m.formError), max(1, m.width-4), "")))
	}
	return ui.RenderBorderedSection(m.theme, "Custom time range", strings.Join(lines, "\n"), m.width-2)
}
