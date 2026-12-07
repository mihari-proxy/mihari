package traffic

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/diagnostics"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

var groupNames = map[string]string{"program": "Program", "node": "Proxy node", "source": "Source IP", "egress": "Configured egress", "process": "Process instance"}
var sortNames = map[string]string{"name": "Name", "upload": "Upload", "download": "Download", "total": "Total"}

var singleLine = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ")

func plain(s string) string {
	return singleLine.Replace(diagnostics.EscapeTerminal(s))
}
func totals(v protocol.TrafficBytes) string {
	return "↑ " + ui.FormatBytes(v.Upload) + "  ↓ " + ui.FormatBytes(v.Download)
}
func stamp(t time.Time) string {
	return t.Local().Format(time.DateTime)
}
func (m *Model) control(n int, s string) string {
	if m.focused && m.focus == n {
		return m.theme.ControlActive.Render(s)
	}
	return m.theme.Control.Render(s)
}
func (m *Model) View() string {
	if m.editing {
		fields := m.fields
		value := []rune(fields[m.field])
		cursor := min(m.cursor, len(value))
		fields[m.field] = string(value[:cursor]) + "│" + string(value[cursor:])
		return strings.Join([]string{m.theme.Title.Render("Custom time range"), "Local time · YYYY-MM-DD HH:MM", "From  " + fields[0], "To    " + fields[1], m.formError}, "\n")
	}
	lan := "[ ] Include LAN"
	if m.includeLAN {
		lan = "[x] Include LAN"
	}
	if m.saving {
		lan += " …"
	}
	direction := " ↓"
	if m.ascending {
		direction = " ↑"
	}
	lines := []string{
		m.control(focusRange, "Range  "+m.preset) + "  " + m.control(focusLAN, lan),
		m.control(focusOutbound, "Outbound  "+m.outbound) + "  " + m.control(focusGroup, "Group  "+groupNames[m.group]) + "  " + m.control(focusSort, "Sort  "+sortNames[m.sort]+direction),
	}
	q := m.req
	if m.loaded {
		q = m.reportedQuery
	}
	if !q.From.IsZero() {
		lines = append(lines, q.From.Local().Format(minuteLayout)+" — "+q.To.Local().Format(minuteLayout))
	}
	if len(m.filters) > 0 {
		var labels []string
		for _, k := range groups {
			if v, ok := m.labels[k]; ok {
				labels = append(labels, groupNames[k]+" "+plain(v))
			}
		}
		lines = append(lines, strings.Join(labels, "  /  "))
	}
	if m.err != "" {
		lines = append(lines, m.theme.Danger.Render(plain(m.err)))
	}
	if !m.loaded {
		state := "Waiting for history"
		if m.loading {
			state = "Loading history…"
		}
		return strings.Join(append(lines, state), "\n")
	}
	r := m.report
	status := "Collecting"
	if !r.Enabled {
		status = "Collection stopped"
	}
	sampleTime := "No samples yet"
	if !r.LastSample.IsZero() {
		sampleTime = "Data as of " + stamp(r.LastSample)
	}
	lines = append(lines, status+"  ·  "+sampleTime)
	if !r.Earliest.IsZero() && r.Earliest.After(q.From) {
		lines = append(lines, "History available from "+stamp(r.Earliest))
	}
	if r.SaveError != "" {
		savedTime := "No successful save yet"
		if !r.LastSaved.IsZero() {
			savedTime = "Last saved " + stamp(r.LastSaved)
		}
		lines = append(lines, m.theme.Danger.Render("History save failed · "+savedTime+" · "+plain(r.SaveError)))
	}
	if r.SampleError != "" {
		lines = append(lines, m.theme.Warning.Render("Sampling gap · "+plain(r.SampleError)))
	}
	lines = append(lines, "Core  "+totals(r.Core)+"   Filtered  "+totals(r.Filtered), "Unknown source  "+totals(r.UnknownSource))
	if len(r.Trend) > 0 {
		lines = append(lines, strings.Split("Trend  "+trend(r.Trend, q), "\n")...)
	}
	widths := []int{max(7, m.width-31), 9, 9, 9}
	var header []string
	for i, k := range columns {
		label := sortNames[k]
		if i == 0 {
			label = groupNames[m.group]
		}
		if k == m.sort {
			label += direction
		}
		cell := ui.PadCell(label, widths[i], ui.AlignLeft)
		if m.focused && m.focus == focusHeader && i == m.column {
			cell = m.theme.RowFocus.Render(cell)
		}
		header = append(header, cell)
	}
	lines = append(lines, strings.Join(header, " "))
	for i, r := range r.Rows {
		line := fmt.Sprintf("%s %s %s %s", ui.PadCell(plain(r.Label), widths[0], ui.AlignLeft), ui.PadCell(ui.FormatBytes(r.Upload), 9, ui.AlignLeft), ui.PadCell(ui.FormatBytes(r.Download), 9, ui.AlignLeft), ui.FormatBytes(r.Upload+r.Download))
		if m.focused && m.focus == focusRows && i == m.row {
			line = m.theme.RowFocus.Render(line)
		}
		lines = append(lines, line)
	}
	if len(r.Rows) == 0 {
		lines = append(lines, "No matching usage")
	} else if r.Count > len(r.Rows) {
		lines = append(lines, fmt.Sprintf("%d–%d of %d  ·  PgUp/PgDn", m.offset+1, m.offset+len(r.Rows), r.Count))
	}
	for i := range lines {
		lines[i] = ui.TruncateVisible(lines[i], max(1, m.width))
	}
	return strings.Join(lines, "\n")
}
func trend(points []protocol.TrafficPoint, q protocol.TrafficQuery) string {
	n := max(1, q.Points)
	// Unix seconds also cover custom ranges longer than time.Duration.
	count := int((q.To.Unix()-q.From.Unix())/60) + 1
	width := max(1, (count+n-1)/n)
	glyphs := make([]rune, (count+width-1)/width)
	for i := range glyphs {
		glyphs[i] = '·'
	}
	var peak float64
	for _, p := range points {
		peak = max(peak, float64(p.Upload)+float64(p.Download))
	}
	bars := []rune("▁▂▃▄▅▆▇█")
	gap, stopped := false, false
	for _, p := range points {
		index := (p.Minute - q.From.Unix()) / int64(width*60)
		if index < 0 || index >= int64(len(glyphs)) {
			continue
		}
		level := 0
		if peak > 0 {
			level = int(math.Round(7 * (float64(p.Upload) + float64(p.Download)) / peak))
		}
		glyphs[index] = bars[level]
		if p.Stopped {
			glyphs[index] = '×'
			stopped = true
		} else if p.Gap {
			glyphs[index] = '!'
			gap = true
		}
	}
	var legend []string
	if gap {
		legend = append(legend, "! gap")
	}
	if stopped {
		legend = append(legend, "× stopped")
	}
	if len(legend) == 0 {
		return string(glyphs)
	}
	return string(glyphs) + "\n       " + strings.Join(legend, "   ")
}
