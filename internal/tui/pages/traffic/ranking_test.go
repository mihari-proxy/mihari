package traffic

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

func TestRanking_ProgramAndAmountsShareConnsTable(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(64, 30)
	m.loaded = true
	m.focused = true
	m.focus = focusRows
	m.report.Count = 1
	m.report.Rows = []protocol.TrafficRow{{
		Label:        "/very/long/directory/with/a/real/browser.exe",
		TrafficBytes: protocol.TrafficBytes{Upload: 1024, Download: 2048},
	}}
	view := ansi.Strip(m.View())
	for _, want := range []string{"╭", "Programs · 1", "Program", "Upload", "Download", "Total ▼", ui.FocusMarker, "browser.exe", "1.0 KiB", "2.0 KiB", "3.0 KiB"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q in\n%s", want, view)
		}
	}
}

func TestRanking_SelectedRowStaysInShortViewport(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(64, 17)
	m.loaded, m.focused = true, true
	m.focus, m.row = focusRows, 7
	m.report.Count = 38
	for i := range 10 {
		m.report.Rows = append(m.report.Rows, protocol.TrafficRow{Label: fmt.Sprintf("program-%02d", i)})
	}
	view := ansi.Strip(m.View())
	if strings.Count(view, "\n")+1 > 17 || !strings.Contains(view, "› program-07") {
		t.Fatalf("selected row outside viewport:\n%s", view)
	}
}

func TestRanking_WideProgramPathKeepsFilenameAtEachWidth(t *testing.T) {
	m := New(nil, nil)
	m.loaded = true
	m.report.Count = 1
	m.report.Rows = []protocol.TrafficRow{{Label: "/程序/这是一个非常长的路径浏览器程序/browser.exe"}}
	for w := 62; w < 72; w++ {
		m.SetSize(w, 24)
		if view := ansi.Strip(m.ranking(6)); !strings.Contains(view, "browser.exe") {
			t.Fatalf("width %d: filename missing in\n%s", w, view)
		}
	}
}

func TestNarrowProcessHeaderKeepsSortDirection(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(58, 20)
	m.group, m.sort, m.ascending = "process", "name", true
	if v := ansi.Strip(m.ranking(5)); !strings.Contains(v, "Process ▲") {
		t.Fatalf("ascending sort not visible on the compact process header:\n%s", v)
	}
}

func TestRanking_MinimumShellShowsLargeAmountsAndProgram(t *testing.T) {
	m := New(nil, nil)
	// A 72×22 terminal leaves 58 columns and 20 lines for the page.
	m.SetSize(58, 20)
	m.focus, m.focused = focusRows, true
	m.report.Rows = []protocol.TrafficRow{
		{Label: "browser.exe", TrafficBytes: protocol.TrafficBytes{Upload: 1 << 50, Download: 2 << 50}},
		{Label: "worker", TrafficBytes: protocol.TrafficBytes{Upload: math.MaxInt64, Download: math.MaxInt64}},
	}
	m.report.Count = len(m.report.Rows)
	got := strings.Join(strings.Fields(ansi.Strip(m.ranking(8))), " ")
	for _, want := range []string{"› browser.exe 1.0 PiB 2.0 PiB 3.0 PiB", "worker 8.0 EiB 8.0 EiB 16.0 EiB"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
}

func TestSmallestTerminalFitsIPv4SourceAndTotals(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(58, 20)
	m.group = "source"
	m.report.Rows = []protocol.TrafficRow{{Label: "192.168.100.123", TrafficBytes: protocol.TrafficBytes{Download: 1 << 20}}}
	if v := ansi.Strip(m.ranking(5)); !strings.Contains(v, "192.168.100.123") || !strings.Contains(v, "1.0 MiB") {
		t.Fatal(v)
	}
}
