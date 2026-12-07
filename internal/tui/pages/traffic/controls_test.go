package traffic

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

func TestControlsFitLongestOptionsInNavigationOrder(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(60, 30)
	m.preset, m.outbound, m.group, m.sort = "Last month", "direct", "egress", "download"
	m.includeLAN, m.saving, m.ascending = true, true, true
	got := ansi.Strip(m.View())
	end := 0
	for _, label := range []string{"[Range: Last month]", "[x] Include LAN", "[Outbound: Direct]", "[Group: Configured egress]", "[Sort: Download ▲]"} {
		i := strings.Index(got[end:], label)
		if i < 0 {
			t.Fatalf("missing or misplaced %q in\n%s", label, got)
		}
		end += i + len(label)
	}
	for _, line := range strings.Split(got, "\n") {
		if ui.VisibleWidth(line) > m.width {
			t.Fatalf("line exceeds %d cells: %q", m.width, line)
		}
	}
}

func TestDateFormMarksEditingFieldAndKeepsBothValues(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(64, 24)
	m.editing = true
	m.field, m.cursor = 1, 5
	m.fields = [2]string{"2026-12-01 12:00", "2026-12-07 20:00"}
	m.formError = "Enter ordered local dates as YYYY-MM-DD HH:MM"
	got := ansi.Strip(m.View())
	for _, want := range []string{"╭───Custom time range", "2026-12-01 12:00", ui.FocusMarker + "To", "2026-│12-07 20:00", m.formError} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
}

func TestFilterStripUsesFullWidthAndWrapsWholeControls(t *testing.T) {
	m := New(nil, nil)
	first := "Filters [Range: Today] [ ] Include LAN"
	m.SetSize(ui.VisibleWidth(first)+2, 24)
	lines := m.controls()
	if got := ansi.Strip(lines[0]); got != first {
		t.Fatalf("first line = %q, want %q", got, first)
	}
	for _, line := range lines[1:] {
		if !strings.HasPrefix(ansi.Strip(line), "  [") || ui.VisibleWidth(line) > m.width {
			t.Fatalf("bad continuation %q", line)
		}
	}
}
