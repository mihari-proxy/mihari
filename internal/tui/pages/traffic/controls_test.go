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
	for _, label := range []string{"[Range: Last month]", "[x] Include LAN", "[Via: Direct]", "[By: Configured egress]", "[Sort: Download ▲]"} {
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
	if got := m.View(); !strings.Contains(got, "Filters") {
		t.Fatalf("date editor erased underlying page: %s", got)
	}
	m.field, m.cursor = 1, 5
	m.fields = [2]string{"2026-12-01 12:00", "2026-12-07 20:00"}
	m.formError = "Enter ordered local dates as YYYY-MM-DD HH:MM"
	got := ansi.Strip(m.RangeDialog(120))
	for _, want := range []string{"Enter apply", "Esc cancel", "╭───Custom time range", "2026-12-01 12:00", ui.FocusMarker + "To", "2026-│12-07 20:00", m.formError} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
}

func TestControlsMatchConnectionsStripAndWrapInsideFrame(t *testing.T) {
	m := New(nil, nil)
	m.SetContentFocused(true)
	m.focus = focusSort
	choices := []string{"[Range: Today]", "[ ] Include LAN", "[Via: Proxy]", "[By: Program]", "[Sort: Total ▼]"}
	for _, tc := range []struct {
		width int
		split int
	}{
		{84, 5},
		{58, 3},
	} {
		m.SetSize(tc.width, 24)
		want := []string{ui.RenderControlStrip(m.theme, choices[:tc.split], focusSort, true, "  ")}
		if tc.split < len(choices) {
			want = append(want, ui.RenderControlStrip(m.theme, choices[tc.split:], focusSort-tc.split, true, "  "))
		}
		lines := m.controls()
		if len(lines) != len(want) {
			t.Fatalf("width %d: got %d lines, want %d", tc.width, len(lines), len(want))
		}
		for i, line := range lines {
			if line != want[i] || ui.VisibleWidth(line) > m.width-4 {
				t.Fatalf("width %d line %d:\ngot  %q\nwant %q", tc.width, i, line, want[i])
			}
		}
	}
}

func TestFilterDropdownAnchorsToWrappedGroupChip(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(58, 20)
	m.SetContentFocused(true)
	m.focus = focusGroup
	base := strings.Split(ansi.Strip(m.View()), "\n")
	m.key("enter")
	lines := strings.Split(ansi.Strip(m.View()), "\n")
	for row, line := range base {
		before, _, ok := strings.Cut(line, "[By: Program]")
		if !ok {
			continue
		}
		x := ui.VisibleWidth(before)
		if row+1 >= len(lines) || !strings.HasPrefix(ansi.Cut(lines[row+1], x, m.width), "╭") ||
			!strings.Contains(strings.Join(lines, "\n"), "Source IP") {
			t.Fatalf("menu does not start below Group (x=%d y=%d):\n%s", x, row, strings.Join(lines, "\n"))
		}
		return
	}
	t.Fatal("Group chip missing")
}

func TestShortMenuOpensAboveChipAndShowsCursorAfterScrolling(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(58, 10)
	m.SetContentFocused(true)
	m.focus = focusSort
	m.key("enter")
	m.menuKey("end")
	view := ansi.Strip(m.View())
	lines := strings.Split(view, "\n")
	chipY, choiceY := -1, -1
	for i, line := range lines {
		if strings.Contains(line, "[Sort: Total ▼]") {
			chipY = i
		}
		if strings.Contains(line, "› Total ▲") {
			choiceY = i
		}
		if ui.VisibleWidth(line) > m.width {
			t.Fatalf("popup overflows pane: %s", line)
		}
	}
	if choiceY < 0 || chipY <= choiceY || chipY >= m.height || !strings.Contains(strings.Join(strings.Fields(view), " "), "Total ▼ ✓") {
		t.Fatalf("lost chip, cursor or current option:\n%s", view)
	}
}

func TestVerticalControlsFollowVisibleColumns(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(58, 20)
	for _, tc := range []struct{ from, step, want int }{
		{focusRange, 1, focusGroup}, {focusLAN, 1, focusSort}, {focusSort, -1, focusLAN},
		{focusRange, -1, focusRange}, {focusSort, 1, focusSearch},
	} {
		m.focus = tc.from
		if got := m.verticalControl(tc.step); got != tc.want {
			t.Errorf("focus %d move %d: got %d, want %d", tc.from, tc.step, got, tc.want)
		}
	}
}
