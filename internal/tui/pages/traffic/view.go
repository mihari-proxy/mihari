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

// View renders usage, filters and the ranking in reading order.
func (m *Model) View() string {
	if m.editing {
		return m.rangeForm()
	}
	q := m.displayedQuery()
	filters := m.filterLines()
	if !m.loaded {
		message := m.theme.Muted.Render("Waiting for history")
		switch {
		case m.err != "":
			message = m.theme.Danger.Render(plain(m.err))
		case m.loading:
			message = m.theme.Muted.Render("Loading history…")
		}
		return ui.RenderBorderedSection(m.theme, "Usage", message, m.width-2) + "\n" + strings.Join(filters, "\n")
	}
	usage := m.usageLines(q)
	top := ui.RenderBorderedSection(m.theme, "Usage", strings.Join(usage, "\n"), m.width-2)
	height := m.height - len(usage) - 2 - len(filters)
	parts := append([]string{top}, filters...)
	if height > 0 {
		parts = append(parts, m.ranking(height))
	}
	return strings.Join(parts, "\n")
}

func (m *Model) displayedQuery() protocol.TrafficQuery {
	if m.loaded {
		return m.reportedQuery
	}
	return m.req
}

func (m *Model) filterLines() []string {
	controls := m.controls()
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
	return controls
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
	// Put the measured period and freshness on one line when both fit.
	timing := status + " · " + m.theme.Muted.Render(asOf)
	var lines []string
	if ui.VisibleWidth(timing) > width {
		lines = append(lines, status)
		timing = m.theme.Muted.Render(asOf)
	}
	if !q.From.IsZero() {
		period := m.theme.Muted.Render(q.From.Local().Format(minuteLayout) + " — " + q.To.Local().Format(minuteLayout))
		if ui.VisibleWidth(timing+"   "+period) <= width {
			timing += "   " + period
		} else {
			lines = append(lines, timing)
			timing = period
		}
	}
	lines = append(lines, timing)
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
	var inline, headings, amounts, stacked []string
	for i, value := range values {
		label := m.theme.TableHeader.Render(labels[i])
		up := "↑ " + rankingAmount(uint64(max(0, value.Upload)))
		down := "↓ " + rankingAmount(uint64(max(0, value.Download)))
		pair := ui.StyleTrafficPair(m.theme, up, down)
		inline = append(inline, label+" "+pair)
		w := max(ui.VisibleWidth(pair), len(labels[i]))
		headings = append(headings, ui.PadCell(label, w, ui.AlignLeft))
		amounts = append(amounts, ui.PadCell(pair, w, ui.AlignLeft))
		line := ui.PadCell(label, 14, ui.AlignLeft) + "  " + ui.StyleTrafficPair(m.theme, ui.PadCell(up, 12, ui.AlignRight), ui.PadCell(down, 12, ui.AlignRight))
		if ui.VisibleWidth(line) > width {
			stacked = append(stacked, label, pair)
		} else {
			stacked = append(stacked, line)
		}
	}
	if line := ui.JoinCells(inline, 3); ui.VisibleWidth(line) <= width {
		return []string{line}
	}
	if line := ui.JoinCells(amounts, 3); ui.VisibleWidth(line) <= width {
		return []string{ui.JoinCells(headings, 3), line}
	}
	return stacked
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
