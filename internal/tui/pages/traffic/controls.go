package traffic

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

// controls lays out whole controls in keyboard order in the section body.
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
	width := max(1, m.width-4)
	const gap = "  "
	var lines []string
	start, used := 0, 0
	for i := range items {
		items[i] = ui.TruncateVisible(items[i], width)
		w := ui.VisibleWidth(items[i])
		if i > start && used+len(gap)+w > width {
			lines = append(lines, ui.RenderControlStrip(m.theme, items[start:i], m.focus-start, m.focused && m.focus <= focusSort, gap))
			start, used = i, 0
		}
		if i > start {
			used += len(gap)
		}
		used += w
	}
	return append(lines, ui.RenderControlStrip(m.theme, items[start:], m.focus-start, m.focused && m.focus <= focusSort, gap))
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
