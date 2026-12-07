package traffic

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

// controls wraps whole controls in keyboard order beneath the traffic summary.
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
		"[Outbound: " + outbound + "]",
		"[Group: " + groupNames[m.group] + "]",
		"[Sort: " + sortNames[m.sort] + " " + direction + "]",
	}
	width := max(1, m.width)
	line := m.theme.Title.Render(ui.TruncateVisible("Filters", width))
	indent := strings.Repeat(" ", min(2, width-1))
	var lines []string
	for i, item := range items {
		separator := " "
		if ui.VisibleWidth(line)+1+ui.VisibleWidth(item) > width {
			lines = append(lines, line)
			line, separator = indent, ""
		}
		item = ui.TruncateVisible(item, width-ui.VisibleWidth(line)-len(separator))
		focused := m.focused && m.focus <= focusSort
		line += separator + ui.RenderControlStrip(m.theme, []string{item}, m.focus-i, focused, "")
	}
	return append(lines, line)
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
