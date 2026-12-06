package system

import (
	"fmt"
	"strings"

	lipgloss "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/mihari-proxy/mihari/internal/diagnostics"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

var dnsFields = []struct{ key, label, help string }{
	{"enable", "DNS resolver", "Run the built-in resolver."},
	{"ipv6", "IPv6 responses", "Return IPv6 addresses for AAAA queries."},
	{"enhanced-mode", "Enhanced mode", "Choose how DNS answers are mapped to proxy traffic."},
	{"nameserver", "Primary resolvers", "Resolve ordinary DNS queries."},
	{"default-nameserver", "Bootstrap resolvers", "Look up DNS server hostnames."},
	{"proxy-server-nameserver", "Proxy host resolvers", "Look up proxy server hostnames."},
	{"respect-rules", "DNS routing", "Apply routing rules to DNS connections."},
	{"fallback", "Fallback resolvers", "Use alternative resolvers for fallback queries."},
}

func (m *Model) dnsForm(width, height int) string {
	o := &m.overrides
	var lines []string
	budget := max(1, height-1)
	start, end := 0, 1
	for i, field := range dnsFields {
		first := len(lines)
		value := o.draft.DNS[field.key]
		mode := dnsModeLabel(dnsChoice(value)) + " ▾"
		label := ui.TruncateVisible(field.label, max(1, width-lipgloss.Width(mode)-3))
		gap := strings.Repeat(" ", max(1, width-lipgloss.Width(label)-lipgloss.Width(mode)-2))
		marker := "  "
		if i == o.selected && !o.previewFocus && o.dnsAction == "" {
			marker = m.theme.Title.Render("› ")
			mode = m.theme.RowSelected.Render(mode)
		}
		lines = append(lines, marker+lipgloss.NewStyle().Bold(true).Render(label)+gap+mode)
		description := field.key + " · " + field.help
		for _, line := range strings.Split(ansi.Wrap(description, max(1, width-2), ""), "\n") {
			lines = append(lines, "  "+m.theme.Muted.Render(line))
		}
		if i == o.selected {
			if !o.choosingMode {
				for _, line := range strings.Split(ansi.Wrap(dnsChoiceHelp(dnsChoice(value)), max(1, width-2), ""), "\n") {
					lines = append(lines, "  "+m.theme.Muted.Render(line))
				}
			}
			if len(value.Servers) > 0 {
				detail := diagnostics.EscapeTerminal(value.Servers[0])
				if n := len(value.Servers) - 1; n > 0 {
					detail += fmt.Sprintf(" (+%d)", n)
				}
				lines = append(lines, "  "+ui.TruncateVisible(detail, width-2))
			}
			start, end = first, len(lines)
			if o.choosingMode {
				menu, focus := m.dnsModeMenu(width - 2)
				menuStart := len(lines)
				start = menuStart + focus
				for _, line := range menu {
					lines = append(lines, "  "+line)
				}
				end = min(len(lines), start+1+budget/2)
				if len(menu) <= budget {
					start, end = menuStart, len(lines)
				}
			}
		}
		if i+1 < len(dnsFields) {
			lines = append(lines, "")
		}
	}
	heading := "DNS fields"
	if o.choosingMode {
		heading += " · " + dnsFields[o.selected].label
	}
	top := ui.EnsureLineVisible(0, budget, len(lines), start, end)
	window := strings.Join(ui.SliceLines(lines, top, budget), "\n")
	if height > 1 {
		window = m.theme.Title.Render(ui.TruncateVisible(heading, width)) + "\n" + window
	}
	return lipgloss.NewStyle().Width(width).Height(height).MaxHeight(height).Render(window)
}

func (m *Model) dnsModeMenu(width int) ([]string, int) {
	o := &m.overrides
	key := dnsFields[o.selected].key
	options := dnsChoices(key)
	current := dnsChoice(o.draft.DNS[key])
	rows := []string{m.theme.Title.Render("Choose mode")}
	focus := 0
	for i, choice := range options {
		marker := "○ "
		if choice == current {
			marker = "● "
		}
		row := marker + dnsModeLabel(choice)
		if i == o.modeIndex {
			focus = len(rows) + 1 // top border
			row = m.theme.RowSelected.Render("› " + row)
		} else {
			row = "  " + row
		}
		rows = append(rows, ui.TruncateVisible(row, width-4))
	}
	rows = append(rows, m.theme.Muted.Render(ansi.Wrap(dnsChoiceHelp(options[o.modeIndex]), max(1, width-4), "")))
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(m.theme.ColorSurfaceBorder).Padding(0, 1).Width(width)
	return strings.Split(box.Render(strings.Join(rows, "\n")), "\n"), focus
}

func (m *Model) dnsFormActions() string {
	o := &m.overrides
	switch {
	case o.saving:
		return "Saving…"
	case o.confirmDiscard:
		return "[Discard] Enter  [Keep editing] Esc"
	case o.choosingMode:
		return "[Apply mode] Enter  [Cancel] Esc"
	case o.multiline() && o.previewFocus:
		return "[Return to editor] Ctrl+P"
	case o.multiline():
		return "[Accept] Tab  [Cancel edit] Esc  [Save] Ctrl+S"
	default:
		cancel, save := "[Cancel]", "[Save]"
		switch o.dnsAction {
		case "cancel":
			cancel = m.theme.RowSelected.Render("› " + cancel)
		case "save":
			save = m.theme.RowSelected.Render("› " + save)
		}
		return cancel + " " + m.theme.Muted.Render("Esc") + "  " + save + " " + m.theme.Muted.Render("Ctrl+S")
	}
}
