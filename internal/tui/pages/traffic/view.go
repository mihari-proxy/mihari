package traffic

import (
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
func stamp(t time.Time) string {
	return t.Local().Format(time.DateTime)
}

// View places the ranking directly below its controls and keeps usage context
// outside the row viewport, even when diagnostic lines appear mid-session.
func (m *Model) View() string {
	if m.editing {
		return m.rangeForm()
	}
	q := m.req
	if m.loaded {
		q = m.reportedQuery
	}
	controls := m.controls()
	if !q.From.IsZero() {
		period := q.From.Local().Format(minuteLayout) + " — " + q.To.Local().Format(minuteLayout)
		controls = append(controls, m.theme.Muted.Render(period))
	}
	if len(m.stack) > 0 {
		const sep = "  ›  "
		part := max(1, (m.width-4-(len(m.stack)-1)*ui.VisibleWidth(sep))/len(m.stack))
		var crumbs []string
		for _, step := range m.stack {
			group := groupNames[step.group]
			label := m.labels[step.group]
			if part < len(group)+10 {
				crumbs = append(crumbs, rankingLabel(step.group, label, part))
			} else {
				crumbs = append(crumbs, group+" "+rankingLabel(step.group, label, part-len(group)-1))
			}
		}
		controls = append(controls, m.theme.Info.Render(strings.Join(crumbs, sep)))
	}
	frame := func(title string, lines []string) string {
		return ui.RenderBorderedSection(m.theme, title, strings.Join(lines, "\n"), m.width-2)
	}
	bar := frame(ui.ControlsSectionTitle, controls)
	if !m.loaded {
		message := m.theme.Muted.Render("Waiting for history")
		switch {
		case m.err != "":
			message = m.theme.Danger.Render(plain(m.err))
		case m.loading:
			message = m.theme.Muted.Render("Loading history…")
		}
		return bar + "\n" + frame(rankingTitles[m.group], []string{message})
	}
	usage := m.usageLines(q)
	available := m.height - len(controls) - 2 - len(usage)
	footer := frame("Usage", usage)
	if available >= 7 {
		available -= 2 // Usage borders leave at least one row in a framed table.
	} else {
		footer = strings.Join(usage, "\n")
	}
	return strings.Join([]string{bar, m.ranking(max(1, available)), footer}, "\n")
}

func (m *Model) usageLines(q protocol.TrafficQuery) []string {
	r := m.report
	width := max(1, m.width-4)
	status := ui.StatusDot(m.theme, ui.TonePositive, "Collecting")
	if !r.Enabled {
		status = ui.StatusDot(m.theme, ui.ToneNeutral, "Collection stopped")
	}
	asOf := "No samples yet"
	if !r.LastSample.IsZero() {
		asOf = "Data as of " + stamp(r.LastSample)
	}
	lines := []string{status + " · " + m.theme.Muted.Render(asOf)}
	if ui.VisibleWidth(lines[0]) > width {
		lines = []string{status, m.theme.Muted.Render(asOf)}
	}
	lines = append(lines, m.metricLines(width)...)
	if len(r.Trend) > 0 {
		graph := trend(r.Trend, q)
		plot, legend, _ := strings.Cut(graph, "\n")
		line := m.theme.Muted.Render("Trend  ") + plot
		if legend != "" && ui.VisibleWidth(line+"   "+strings.TrimSpace(legend)) <= width {
			line += "   " + m.theme.Muted.Render(strings.TrimSpace(legend))
			legend = ""
		}
		lines = append(lines, line)
		if legend != "" {
			lines = append(lines, m.theme.Muted.Render(legend))
		}
	}
	if !r.Earliest.IsZero() && r.Earliest.After(q.From) {
		lines = append(lines, m.theme.Muted.Render("History available from "+stamp(r.Earliest)))
	}
	if r.SaveError != "" {
		last := "No successful save yet"
		if !r.LastSaved.IsZero() {
			last = "Last saved " + stamp(r.LastSaved)
		}
		failure := "History save failed · " + plain(r.SaveError)
		if ui.VisibleWidth(failure+" · "+last) <= width {
			lines = append(lines, m.theme.Danger.Render(failure+" · "+last))
		} else {
			lines = append(lines, m.theme.Danger.Render(failure), m.theme.Muted.Render(last))
		}
	}
	if r.SampleError != "" {
		lines = append(lines, m.theme.Warning.Render("Sampling gap · "+plain(r.SampleError)))
	}
	if m.err != "" {
		lines = append(lines, m.theme.Danger.Render(plain(m.err)))
	}
	for i, line := range lines {
		lines[i] = ui.TruncateVisible(line, width)
	}
	return lines
}

func (m *Model) metricLines(width int) []string {
	labels := []string{"Filtered", "Core", "Unknown source"}
	values := []protocol.TrafficBytes{m.report.Filtered, m.report.Core, m.report.UnknownSource}
	var headings, amounts []string
	for i, value := range values {
		pair := ui.StyleTrafficPair(m.theme, "↑ "+ui.FormatBytes(value.Upload), "↓ "+ui.FormatBytes(value.Download))
		w := max(ui.VisibleWidth(pair), len(labels[i]))
		headings = append(headings, m.theme.TableHeader.Render(ui.PadCell(labels[i], w, ui.AlignLeft)))
		amounts = append(amounts, ui.PadCell(pair, w, ui.AlignLeft))
	}
	if ui.VisibleWidth(ui.JoinCells(amounts, 3)) <= width {
		return []string{ui.JoinCells(headings, 3), ui.JoinCells(amounts, 3)}
	}
	var rows []string
	for i, value := range values {
		up := ui.PadCell("↑ "+ui.FormatBytes(value.Upload), 12, ui.AlignRight)
		down := ui.PadCell("↓ "+ui.FormatBytes(value.Download), 12, ui.AlignRight)
		rows = append(rows, m.theme.TableHeader.Render(ui.PadCell(labels[i], 14, ui.AlignLeft))+"  "+ui.StyleTrafficPair(m.theme, up, down))
	}
	return rows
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
