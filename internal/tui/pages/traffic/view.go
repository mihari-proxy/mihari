package traffic

import (
	"math"
	"strings"
	"time"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/diagnostics"
	"github.com/mihari-proxy/mihari/internal/traffic/usagefmt"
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
	controls := m.filterLines()
	bar := ui.RenderBorderedSection(m.theme, "Filters", strings.Join(controls, "\n"), m.width-2)
	title := "Usage"
	var usage []string
	height := m.height - len(controls) - 4 // Upper section borders.
	if m.loaded {
		title, usage, height = m.summaryLayout(height)
	} else {
		message := "Waiting for history"
		if m.loading {
			message = "Loading history…"
		}
		status := m.theme.Muted.Render(message)
		if m.err != "" {
			status = m.theme.Danger.Render(plain(m.err))
		}
		usage = []string{status}
		height -= len(usage)
	}
	top := ui.RenderBorderedSection(m.theme, title, strings.Join(usage, "\n"), m.width-2)
	page := strings.Join([]string{top, bar, m.ranking(height)}, "\n")
	if m.menu != nil {
		return m.overlayFilterMenu(page, len(usage)+3)
	}
	return page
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
	return append(controls, m.searchBar())
}

// summaryLayout reserves space for the active ranking even when a refresh
// reports several outages. Paging uses the same available list height.
func (m *Model) summaryLayout(height int) (string, []string, int) {
	q := m.displayedQuery()
	title, lines := m.summary(q, false)
	if height-len(lines) < 3 {
		title, lines = m.summary(q, true)
	}
	return title, lines, height - len(lines)
}

// summary keeps timestamps in the title when space allows. The controls and
// table use the same rounded sections as the Connections page.
func (m *Model) summary(q protocol.TrafficQuery, compact bool) (string, []string) {
	r := m.report
	width := max(1, m.width-4)
	status := m.theme.Success.Render("Collecting")
	if !r.Enabled {
		status = m.theme.Muted.Render("Collection stopped")
	}
	title := "Usage · " + status
	asOf := "No samples yet"
	if !r.LastSample.IsZero() {
		asOf = "Data as of " + stamp(r.LastSample)
	}
	lines := m.metricLines(width)
	if compact && ui.VisibleWidth(title+" · "+asOf) > width {
		title = status
	}
	if ui.VisibleWidth(title+" · "+asOf) <= width {
		title += m.theme.Muted.Render(" · " + asOf)
	} else {
		lines = append(lines, m.theme.Muted.Render(asOf))
	}
	period := displayPeriod(q)
	if len(r.Trend) > 0 {
		plot, legend, _ := strings.Cut(trend(r.Trend, q), "\n")
		graph := m.theme.Muted.Render("Trend  ") + m.theme.Info.Render(plot)
		if legend != "" && ui.VisibleWidth(graph+"  "+strings.TrimSpace(legend)) <= width {
			graph += "  " + m.theme.Muted.Render(strings.TrimSpace(legend))
			legend = ""
		}
		if period != "" && ui.VisibleWidth(graph+"   "+period) <= width {
			graph += "   " + m.theme.Muted.Render(period)
			period = ""
		}
		lines = append(lines, graph)
		if legend != "" {
			if compact && period != "" {
				key := strings.Join(strings.Fields(legend), " ")
				if ui.VisibleWidth(key+" "+period) <= width {
					legend = key + " " + period
					period = ""
				}
			}
			lines = append(lines, m.theme.Muted.Render(legend))
		}
	}
	if period != "" {
		lines = append(lines, m.theme.Muted.Render(period))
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
		if compact {
			failure = compactNotice("Save · "+plain(r.SaveError), width-ui.VisibleWidth(last)-3)
		}
		if ui.VisibleWidth(failure+" · "+last) <= width {
			lines = append(lines, m.theme.Danger.Render(failure+" · "+last))
		} else {
			lines = append(lines, m.theme.Danger.Render(failure), m.theme.Muted.Render(last))
		}
	}
	if compact && r.SampleError != "" && m.err != "" {
		half := (width - 3) / 2
		lines = append(lines, m.theme.Warning.Render(compactNotice("Sampling gap · "+plain(r.SampleError), half))+" · "+m.theme.Danger.Render(compactNotice("Refresh · "+plain(m.err), width-3-half)))
	} else {
		if r.SampleError != "" {
			lines = append(lines, m.theme.Warning.Render("Sampling gap · "+plain(r.SampleError)))
		}
		if m.err != "" {
			lines = append(lines, m.theme.Danger.Render(plain(m.err)))
		}
	}
	for i, line := range lines {
		lines[i] = ui.TruncateVisible(line, width)
	}
	return title, lines
}

// F2 retains the full diagnostic when two notices share one narrow line.
func compactNotice(s string, width int) string {
	if ui.VisibleWidth(s) <= width {
		return s
	}
	return ui.TruncateVisible(s, width-3) + " F2"
}

func displayPeriod(q protocol.TrafficQuery) string {
	if q.From.IsZero() {
		return ""
	}
	from, to := q.From.Local(), q.To.Local()
	end := to.Format(minuteLayout)
	if from.Format(time.DateOnly) == to.Format(time.DateOnly) {
		end = to.Format("15:04")
	}
	return from.Format(minuteLayout) + " — " + end
}

func (m *Model) metricLines(width int) []string {
	labels := []string{"Filtered", "Core", "Unknown source"}
	values := []protocol.TrafficBytes{m.report.Filtered, m.report.Core, m.report.UnknownSource}
	var inline, headings, amounts, stacked []string
	for i, value := range values {
		label := m.theme.TableHeader.Render(labels[i])
		up := "↑ " + usagefmt.Amount(uint64(max(0, value.Upload)))
		down := "↓ " + usagefmt.Amount(uint64(max(0, value.Download)))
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
