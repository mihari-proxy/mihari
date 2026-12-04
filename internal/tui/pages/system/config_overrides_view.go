package system

import (
	"fmt"
	"reflect"
	"strings"

	lipgloss "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/diagnostics"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

func (m *Model) overrideHint() string {
	o := &m.overrides
	if o.category == "" {
		return "↑/↓ select · Enter open · Esc back"
	}
	toggle := "Ctrl+O Full preview"
	if o.full {
		toggle = "Ctrl+O Focused preview"
	}
	if o.reveal {
		toggle += " · Ctrl+R hide passwords"
	} else {
		toggle += " · Ctrl+R reveal"
	}
	if o.confirmDiscard {
		return "Enter discard · Esc keep editing"
	}
	if o.multiline() && o.previewFocus {
		return "Ctrl+P edit · ↑/↓ scroll · PgUp/PgDn page · " + toggle
	}
	if o.multiline() {
		return "Ctrl+P preview · Tab accept · Ctrl+S save · Esc cancel · " + toggle
	}
	if o.choosingMode {
		return "↑/↓ choose · Enter apply · Esc cancel"
	}
	if o.edit != "" {
		return "Tab accept · Ctrl+S save · Esc cancel · " + toggle
	}
	if o.previewFocus {
		return "↑/↓ scroll · PgUp/PgDn page · Tab edit · " + toggle
	}
	if o.category == "dns" {
		return "Tab preview  ↑/↓ field  Enter edit  m choose mode  ←/→ change  Ctrl+S save  " + toggle
	}
	return "Tab preview  ↑/↓ select  Enter open  a add  i import  Ctrl+S save  " + toggle
}

// Dimensions exclude the shell padding and the section frame. At narrow
// widths Tab gives the active pane the entire workspace.
func (m *Model) overridePaneDimensions() (controls, preview, height int) {
	width := ui.SectionTextWidth(ui.FullSectionInner(m.layoutWidth()))
	height = max(1, m.height-4) // frame, action bar, and rule above the bar
	if width < 82 || m.overrides.multiline() {
		return width, 0, height
	}
	controls = max(34, width*2/5)
	return controls, width - controls - 3, height
}

func (m *Model) overrideView() string {
	o := &m.overrides
	inner := ui.FullSectionInner(m.layoutWidth())
	width := ui.SectionTextWidth(inner)
	title := "Configuration Overrides"
	var body string
	switch {
	case o.category == "":
		var lines []string
		for i, label := range overrideEditors {
			row := "  " + label
			if i == o.menu {
				row = m.theme.RowSelected.Render("▸ " + label)
			}
			lines = append(lines, row)
		}
		body = strings.Join(lines, "\n")
	case !o.loaded:
		title += " · " + overrideEditors[o.menu]
		body = "Loading…"
		if o.notice != "" {
			body = diagnostics.EscapeTerminal(o.notice)
		}
	default:
		title += " · " + overrideEditors[o.menu]
		left, right, height := m.overridePaneDimensions()
		switch {
		case right > 0:
			divider := strings.TrimSuffix(strings.Repeat(" │ \n", height), "\n")
			body = lipgloss.JoinHorizontal(lipgloss.Top, m.overrideControls(left, height), m.theme.Muted.Render(divider), m.overridePreviewView(right, height))
		case o.previewFocus:
			body = m.overridePreviewView(left, height)
		default:
			body = m.overrideControls(left, height)
		}
		rule := m.theme.Muted.Render(strings.Repeat("─", width))
		if right == 0 && !o.previewFocus && o.previewError != "" {
			rule = m.theme.Danger.Render(ui.TruncateVisible(o.hiddenPreviewFailure(), width))
		}
		body += "\n" + rule + "\n" + ui.TruncateVisible(m.overrideStatusLine(), width)
	}
	frame := ui.RenderBorderedSection(m.theme, title, body, inner)
	return strings.Join(ui.SliceLines(strings.Split(frame, "\n"), 0, m.height), "\n")
}

func (o *overrideUI) hiddenPreviewFailure() string {
	switch {
	case o.confirmDiscard || o.saving || o.choosingMode || o.edit != "" && !o.multiline():
		// Preview navigation is unavailable in these states.
		summary, _, _ := strings.Cut(o.previewError, "\n")
		return "Preview failed · " + diagnostics.EscapeTerminal(summary)
	case o.multiline():
		return "Preview failed · Ctrl+P view details"
	default:
		return "Preview failed · Tab view details"
	}
}

func (m *Model) overrideStatusLine() string {
	o := &m.overrides
	switch {
	case o.confirmDiscard:
		return "Discard changes? Enter discard · Esc keep editing"
	case o.saving:
		return "Working…"
	case o.notice != "":
		return diagnostics.EscapeTerminal(o.notice)
	case o.multiline() && o.previewFocus:
		return "Read-only preview · Ctrl+P return to draft"
	case o.edit != "":
		return "Editing draft"
	case !reflect.DeepEqual(o.draft, o.status.Config):
		return "Unsaved changes · Ctrl+S save · Esc cancel"
	default:
		return "No changes · Esc back"
	}
}

var dnsFieldHelp = map[string]string{
	"enable":                  "Enable or disable the DNS resolver.",
	"ipv6":                    "Allow the resolver to return IPv6 addresses.",
	"enhanced-mode":           "Choose how the resolver handles proxy lookups.",
	"nameserver":              "Resolvers used for ordinary DNS queries.",
	"default-nameserver":      "Resolvers used to look up DNS server hostnames.",
	"proxy-server-nameserver": "Resolvers used to look up proxy server hostnames.",
	"respect-rules":           "Route DNS connections using the configured routing rules.",
	"fallback":                "Alternative resolvers for fallback queries.",
}

func (m *Model) overrideControls(width, height int) string {
	o := &m.overrides
	pane := lipgloss.NewStyle().Width(width).Height(height).MaxHeight(height)
	if o.edit != "" {
		label := map[string]string{"new name": "New fragment name", "name": "Rename fragment", "import path": "Import local YAML file"}[o.edit]
		input := o.input.View()
		switch o.edit {
		case "YAML":
			label = "Edit YAML · " + diagnostics.EscapeTerminal(o.focusedFragmentName())
			input = strings.ReplaceAll(input, yamlReplacementCell, "�")
		case "servers":
			label = dnsFields[o.selected] + " · One resolver per line"
		}
		return pane.Render(m.theme.Title.Render(ui.TruncateVisible(label, width)) + "\n" + input)
	}
	heading := "DNS fields"
	var rows []string
	var help string
	selected := o.selected
	if o.choosingMode {
		field := dnsFields[o.selected]
		heading = "Choose mode · " + field
		options := dnsChoices(field)
		selected = o.modeIndex
		for _, choice := range options {
			row := dnsModeLabel(choice)
			if choice == dnsChoice(o.draft.DNS[field]) {
				row += " ✓"
			}
			rows = append(rows, row)
		}
		help = dnsChoiceHelp(options[selected])
	} else if o.category == "dns" {
		for _, key := range dnsFields {
			v := o.draft.DNS[key]
			value := dnsChoice(v)
			if len(v.Servers) > 0 {
				value += fmt.Sprintf(" (%d)", len(v.Servers))
			}
			rows = append(rows, key+strings.Repeat(" ", max(1, width-2-len(key)-len(value)))+value)
		}
		key := dnsFields[o.selected]
		help = dnsFieldHelp[key] + "\n" + dnsChoiceHelp(dnsChoice(o.draft.DNS[key]))
		if servers := o.draft.DNS[key].Servers; len(servers) > 0 {
			help += "\n" + diagnostics.EscapeTerminal(strings.Join(servers, "\n"))
		}
	} else {
		heading = fmt.Sprintf("Application order (%d)", len(o.draft.Fragments))
		for i, f := range o.draft.Fragments {
			state := "[off]"
			if f.Enabled {
				state = "[on] "
			}
			rows = append(rows, fmt.Sprintf("%d. %s %s", i+1, state, diagnostics.EscapeTerminal(f.Name)))
		}
		rows = append(rows, "[ + Add fragment ]", "[ ↑ Import file ]")
		switch {
		case selected == len(o.draft.Fragments):
			help = "Name the fragment, then type or paste its YAML."
		case selected > len(o.draft.Fragments):
			help = "Enter the path to a local YAML file to add its contents to this draft."
		default:
			help = "Enabled fragments apply from top to bottom, before DNS and authentication overrides."
			help += "\nSpace enable/disable · r rename\nK/J move up/down · d delete"
		}
	}
	header := []string{m.theme.Title.Render(ui.TruncateVisible(heading, width))}
	if o.category == "fragments" && height >= 4 && len(o.draft.Fragments) == 0 {
		header = append(header, m.theme.Muted.Render("No YAML fragments"))
	}
	if height >= 10 {
		header = append(header, "")
	}
	details := strings.Split(ansi.Wrap(help, width, ""), "\n")
	budget := height - len(header)
	detailLines := min(len(details), max(0, budget-1-min(len(rows), max(1, budget/2))))
	listHeight := max(1, budget)
	if detailLines > 0 {
		listHeight -= detailLines + 1
	}
	start, end := ui.VisibleWindow(len(rows), listHeight, 0, false, selected)
	lines := header
	for i, row := range rows[start:end] {
		label := ui.TruncateVisible("  "+row, width)
		if i+start == selected {
			label = ui.TruncateVisible("▸ "+row, width)
			if !o.previewFocus {
				label = m.theme.RowSelected.Render(label)
			}
		}
		lines = append(lines, label)
	}
	if detailLines > 0 {
		lines = append(lines, "", m.theme.Muted.Render(strings.Join(details[:detailLines], "\n")))
	}
	return pane.Render(strings.Join(lines, "\n"))
}

func (o *overrideUI) focusedFragmentName() string {
	if o.newFragment != nil {
		return o.newFragment.Name
	}
	if o.edit == "name" {
		return o.input.Value()
	}
	if o.selected < len(o.draft.Fragments) {
		return o.draft.Fragments[o.selected].Name
	}
	return ""
}

func dnsModeLabel(choice string) string {
	switch choice {
	case "inherit":
		return "Inherit"
	case "delete":
		return "Remove field"
	case "set":
		return "Replace list"
	case "append":
		return "Append resolvers"
	case "remove":
		return "Remove matching resolvers"
	}
	return choice
}

func dnsChoiceHelp(choice string) string {
	switch choice {
	case "inherit":
		return "Inherit the value from the subscription and enabled fragments."
	case "delete":
		return "Remove this field from the generated DNS configuration."
	case "append":
		return "Append the listed resolvers to the inherited list."
	case "remove":
		return "Remove matching resolvers from the inherited list."
	case "set":
		return "Replace the resolver list. Enter edits one resolver per line."
	}
	return "Use this value after applying enabled fragments."
}

// overridePreviewDisplay caches wrapped lines for one draft and terminal width.
type overridePreviewDisplay struct {
	width           int
	rows            []overrideWrappedRow
	fields, sources map[string]int
}

type overrideWrappedRow struct {
	text         string
	line         int
	sourceHeader bool
}

func formatOverridePreview(lines []protocol.OverridePreviewLine, width int) overridePreviewDisplay {
	d := overridePreviewDisplay{width: width, fields: make(map[string]int), sources: make(map[string]int)}
	for i, line := range lines {
		if _, ok := d.fields[line.Field]; !ok {
			d.fields[line.Field] = len(d.rows)
		}
		if _, ok := d.sources[line.Source]; !ok {
			d.sources[line.Source] = len(d.rows)
		}
		if line.Source != "" && (i == 0 || line.Source != lines[i-1].Source) {
			header := ui.TruncateVisible("# "+diagnostics.EscapeTerminal(line.Source), width)
			d.rows = append(d.rows, overrideWrappedRow{text: header, line: i, sourceHeader: true})
		}
		mark := "  "
		switch line.Change {
		case "added", "+":
			mark = "+ "
		case "removed", "-":
			mark = "- "
		}
		text := mark + diagnostics.EscapeTerminal(line.Text)
		for _, part := range strings.Split(ansi.Hardwrap(text, width, true), "\n") {
			d.rows = append(d.rows, overrideWrappedRow{text: part, line: i})
		}
	}
	return d
}
func (m *Model) overridePreviewView(width, height int) string {
	o := &m.overrides
	title := "Focused preview"
	if o.full {
		title = "Full preview"
	}
	name := o.status.ActiveName
	if name == "" {
		name = o.status.ActiveID
	}
	if name != "" {
		title += " · " + diagnostics.EscapeTerminal(name)
	} else {
		title += " · No active subscription"
	}
	if o.display.width != width {
		o.display = formatOverridePreview(o.preview, width)
	}
	if o.previewFocus {
		title = "▸ " + title
	}
	visible := []string{m.theme.Title.Render(ui.TruncateVisible(title, width))}
	if height >= 6 {
		visibility := "Passwords masked"
		if o.reveal {
			visibility = "Passwords visible"
		}
		visible = append(visible, m.theme.Muted.Render(ui.TruncateVisible(visibility+" · + added · − removed", width)))
	}
	if len(o.preview) == 0 && !o.previewPending && o.previewError == "" {
		visible = append(visible, m.theme.Muted.Render("No preview lines"))
	}
	if o.previewPending {
		visible = append(visible, "Updating · previous preview is stale")
	}
	if o.previewError != "" {
		visible = append(visible, strings.Split(ansi.Wrap("Preview stale: "+diagnostics.EscapeTerminal(o.previewError), width, ""), "\n")...)
	}
	budget := max(1, height-len(visible))
	if !o.previewFocus {
		var focus int
		var found bool
		if o.category == "dns" {
			focus, found = o.display.fields["dns."+dnsFields[o.selected]]
		} else if name := o.focusedFragmentName(); name != "" {
			focus, found = o.display.sources[name]
		}
		if found {
			o.top = ui.EnsureLineVisible(o.top, budget, len(o.display.rows), focus, focus+1)
		}
	}
	o.top = min(o.top, max(0, len(o.display.rows)-budget))
	window := o.display.rows[o.top:min(len(o.display.rows), o.top+budget)]
	if len(window) > 0 && !window[0].sourceHeader {
		if source := o.preview[window[0].line].Source; source != "" {
			label := "# " + diagnostics.EscapeTerminal(source)
			if height >= 6 {
				visible[1] = m.theme.Muted.Render(ui.TruncateVisible(label, width))
			} else {
				visible[0] = m.theme.Title.Render(ui.TruncateVisible(title+" · "+label, width))
			}
		}
	}
	fragmentName := o.focusedFragmentName()
	for i, row := range window {
		line := o.preview[row.line]
		style := lipgloss.NewStyle()
		if row.sourceHeader {
			visible = append(visible, m.theme.Muted.Render(row.text))
			continue
		}
		switch line.Change {
		case "added", "+":
			style = m.theme.Success
		case "removed", "-":
			style = m.theme.Danger
		}
		selected := false
		if o.category == "dns" {
			field := "dns." + dnsFields[o.selected]
			selected = line.Field == field || strings.HasPrefix(line.Field, field+"[")
		} else if fragmentName != "" {
			selected = line.Source == fragmentName && (i == 0 || window[i-1].sourceHeader)
		}
		if selected {
			style = m.theme.PreviewFocus.Inherit(style).Width(width)
		}
		visible = append(visible, style.Render(row.text))
	}
	return lipgloss.NewStyle().Width(width).Height(height).MaxHeight(height).Render(strings.Join(visible, "\n"))
}
