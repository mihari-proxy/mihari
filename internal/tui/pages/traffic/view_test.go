package traffic

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

func TestTrendDistinguishesStoppedFromSamplingGaps(t *testing.T) {
	q := protocol.TrafficQuery{From: time.Unix(0, 0), To: time.Unix(120, 0), Points: 3}
	points := []protocol.TrafficPoint{
		{Minute: 0, TrafficBytes: protocol.TrafficBytes{Download: 100}},
		{Minute: 60, Gap: true},
		{Minute: 120, Gap: true, Stopped: true},
	}
	got := trend(points, q)
	for _, want := range []string{"█!×", "! gap", "× stopped"} {
		if !strings.Contains(got, want) {
			t.Fatalf("trend %q missing %q", got, want)
		}
	}
	got = trend(points[2:], q)
	if strings.Contains(got, "! gap") || !strings.Contains(got, "× stopped") {
		t.Fatalf("stopped-only range: %q", got)
	}
}

func TestStatsCompactUsageAndFiltersLeadRanking(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(58, 20) // Content pane in a 72×22 terminal.
	m.loaded = true
	m.report = protocol.TrafficReport{
		Enabled: true, Count: 1, Rows: []protocol.TrafficRow{{Label: "browser"}},
		Core:     protocol.TrafficBytes{Download: 300 << 20},
		Filtered: protocol.TrafficBytes{Upload: 20 << 20, Download: 200 << 20},
	}
	v := ansi.Strip(m.View())
	if controls, row, usage := strings.Index(v, "╭───Filters"), strings.Index(v, "browser"), strings.Index(v, "Filtered"); usage < 0 || controls < usage || row < controls {
		t.Fatalf("expected usage, filters, then ranking:\n%s", v)
	}
	for _, want := range []string{"200.0 MiB", "300.0 MiB", "Collecting", "No samples yet"} {
		if !strings.Contains(v, want) {
			t.Errorf("missing %q from compact view:\n%s", want, v)
		}
	}
	if len(strings.Split(v, "\n")) > 20 {
		t.Fatal(v)
	}
	for _, line := range strings.Split(v, "\n") {
		if ui.VisibleWidth(line) > 56 {
			t.Fatalf("line exceeds pane: %q", line)
		}
	}
}

func TestStatsCompactKeepsDrillAndWarningsWithFocusedRow(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(58, 20)
	m.loaded, m.focused = true, true
	m.group, m.preset, m.sort = "process", "Last month", "download"
	m.focus, m.row = focusRows, 2
	m.stack = []navigation{{group: "program"}, {group: "node"}}
	m.labels = map[string]string{"program": "/Applications/LongBrowserBundle.app/Contents/MacOS/browser", "node": "Tokyo"}
	m.filters = m.labels
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
	m.reportedQuery = protocol.TrafficQuery{From: start, To: start.AddDate(0, 1, 0), Points: 45}
	bytes := protocol.TrafficBytes{Upload: 250 << 20, Download: 400 << 20}
	m.report = protocol.TrafficReport{
		Filtered: bytes, Core: bytes, UnknownSource: bytes,
		LastSample: start, LastSaved: start, Earliest: start.Add(time.Minute),
		SampleError: "offline", SaveError: "disk full", Count: 3,
		Trend: []protocol.TrafficPoint{{Minute: start.Unix(), Gap: true}, {Minute: start.AddDate(0, 1, 0).Unix(), Stopped: true}},
		Rows:  []protocol.TrafficRow{{Label: "pid 1"}, {Label: "pid 2"}, {Label: "pid 3"}},
	}
	m.err = "refresh failed"
	view := ansi.Strip(m.View())
	for _, want := range []string{"browser", "Tokyo", "› pid 3", "3/3", "Collection stopped", "Data as of 2026-12-01 00:00:00", "History available from", "Last saved", "disk full", "Sampling gap", "refresh failed", "! gap", "× stopped"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q from compact view:\n%s", want, view)
		}
	}
	if lines := strings.Count(view, "\n") + 1; lines > 20 {
		t.Fatalf("%d lines exceed pane:\n%s", lines, view)
	}
	// Longer diagnostics keep a visible route to the full message and the list.
	m.report.SaveError = strings.Repeat("write failed ", 10)
	m.err = strings.Repeat("read failed ", 10)
	frame := ansi.Strip(m.View())
	if strings.Count(frame, "╭") != 3 || strings.Count(frame, "\n")+1 > 20 || !strings.Contains(frame, "› pid 3") ||
		!strings.Contains(frame, "F2") || !strings.Contains(frame, "3/3") || m.pageLimit() != 1 {
		t.Fatalf("lost focused row or diagnostic access in the minimum terminal:\n%s", frame)
	}
}

func TestStatsFillsAvailableRowsInWideTerminal(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(104, 30)
	m.loaded = true
	m.report.Count = 100
	for i := range 100 {
		m.report.Rows = append(m.report.Rows, protocol.TrafficRow{Label: fmt.Sprintf("program-%d", i)})
	}
	view := ansi.Strip(m.View())
	lines := strings.Split(view, "\n")
	if visible := strings.Count(view, "program-"); len(lines) != 30 || visible != m.pageLimit() || !strings.Contains(lines[len(lines)-3], "program-17 ") {
		t.Fatalf("ranking leaves unused terminal rows (%d/30):\n%s", len(lines), view)
	}
}

func TestStatsThreeFramesKeepFiltersSmallAndListLargest(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(104, 30)
	m.loaded, m.focused = true, true
	m.focus = focusRows
	m.report.Count = 1
	m.report.Rows = []protocol.TrafficRow{{Label: "browser"}}
	frame := ansi.Strip(m.View())
	lines := strings.Split(frame, "\n")
	var tops []int
	for i, line := range lines {
		if strings.HasPrefix(line, "╭") {
			tops = append(tops, i)
			if !strings.HasSuffix(line, "╮") || ui.VisibleWidth(line) != 102 {
				t.Fatalf("inconsistent frame: %q", line)
			}
		}
	}
	if len(tops) != 3 || !strings.Contains(lines[tops[0]], "Usage") || !strings.Contains(lines[tops[1]], "Filters") || !strings.Contains(lines[tops[2]], "Programs") || tops[2]-tops[1] != 4 || len(lines) != 30 || !strings.Contains(lines[29], "1/1") {
		t.Fatal(frame)
	}
}

func TestStatsOwnerResetClearsRankingWhileWaiting(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(84, 26)
	m.report = protocol.TrafficReport{Count: 1, Rows: []protocol.TrafficRow{{Label: "old program"}}}
	m.loaded = true
	m.ResetOwner()
	view := ansi.Strip(m.View())
	if strings.Contains(view, "old program") || !strings.Contains(view, "Waiting for history") || !strings.Contains(view, "Programs · 0") {
		t.Fatal(view)
	}
}
