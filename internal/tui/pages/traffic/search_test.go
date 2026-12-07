package traffic

import (
	"context"
	"errors"
	"github.com/charmbracelet/x/ansi"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

func TestSearchEditsDebounceAndRejectSupersededPage(t *testing.T) {
	c := new(exampleClient)
	m := New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.SetSize(100, 30)
	old := m.SetActive(true)()
	if _, accepted := m.FocusSearch(); !accepted || m.HelpMode() != ui.ModeSearch {
		t.Fatal("Ctrl+F must immediately enter search")
	}
	_, first := m.Update(tea.PasteMsg{Content: "東京"})
	_, second := m.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	if first == nil || second == nil {
		t.Fatal("typing should schedule a debounced read")
	}
	if _, cmd := m.Update(old); cmd != nil {
		t.Fatal("response for the previous query accepted")
	}
	if _, cmd := m.Update(first()); cmd != nil {
		t.Fatal("superseded timer requested history")
	}
	_, cmd := m.Update(second())
	if cmd == nil {
		t.Fatal("latest search missing")
	}
	m.Update(cmd())
	if len(c.queries) != 2 || c.queries[1].Search != "東京s" {
		t.Fatalf("unexpected history reads: %+v", c.queries)
	}
}

func TestSearchPreservesUsageWhileNewRankingPending(t *testing.T) {
	c := new(exampleClient)
	m := New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.SetSize(100, 30)
	initial := m.SetActive(true)().(response)
	initial.report.Filtered.Download = 2048
	initial.report.Trend = []protocol.TrafficPoint{{Minute: m.req.From.Unix(), TrafficBytes: protocol.TrafficBytes{Download: 2048}}}
	m.Update(initial)
	m.FocusSearch()
	_, timer := m.Update(tea.PasteMsg{Content: "browser"})
	check := func() {
		t.Helper()
		view := ansi.Strip(m.View())
		if strings.Contains(view, "program label") || !strings.Contains(view, "2.0 KiB") || !strings.Contains(view, "Trend") {
			t.Fatalf("expected summary without stale results:\n%s", view)
		}
		if m.drill() != nil {
			t.Fatal("stale row could be opened")
		}
	}
	check()
	_, load := m.Update(timer())
	check()
	failed := load().(response)
	failed.err = errors.New("read failed")
	m.Update(failed)
	check()
}

func TestSearchFollowsRankingLevelAndResetsWithOwner(t *testing.T) {
	c := new(exampleClient)
	m := New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.SetSize(100, 30)
	m.Update(m.SetActive(true)())
	key := func(code rune) tea.Cmd {
		t.Helper()
		_, cmd := m.Update(tea.KeyPressMsg{Code: code})
		return cmd
	}
	runQuery := func(cmd tea.Cmd, group, search string) {
		t.Helper()
		if cmd == nil {
			t.Fatal("missing history request")
		}
		m.Update(cmd())
		q := c.queries[len(c.queries)-1]
		if q.Group != group || q.Search != search || q.Offset != 0 {
			t.Fatalf("unexpected query %+v", q)
		}
	}
	key('/')
	m.offset, m.row = 3, 1
	_, obsolete := m.Update(tea.PasteMsg{Content: " fo界 "})
	key(tea.KeyLeft)
	key(tea.KeyLeft)
	_, edit := m.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
	if got := m.search; got != " foo界 " {
		t.Fatalf("edited search: %q", got)
	}
	_, cmd := m.Update(edit())
	runQuery(cmd, "program", "foo界")
	key(tea.KeyDown) // header
	key(tea.KeyDown) // first matching row
	runQuery(key(tea.KeyEnter), "connection", "")
	if _, cmd := m.Update(obsolete()); cmd != nil {
		t.Fatal("parent debounce crossed drill")
	}
	row := m.selected
	runQuery(key(tea.KeyEscape), "program", "foo界")
	if m.focus != focusRows || m.report.Rows[m.row].Key != row {
		t.Fatal("lost original ranking selection")
	}

	m.FocusSearch()
	key(tea.KeyUp) // Range
	for range 3 {
		key(tea.KeyRight)
	} // Group
	key(tea.KeyEnter)
	key(tea.KeyDown)
	runQuery(key(tea.KeyEnter), "node", "foo界")
	m.FocusSearch()
	_, pending := m.Update(tea.PasteMsg{Content: "owner"})
	m.ResetOwner()
	runQuery(m.SetActive(true), "program", "")
	if m.search != "" || m.searching {
		t.Fatal("new owner retained the old query")
	}
	if _, cmd := m.Update(pending()); cmd != nil {
		t.Fatal("old owner debounce crossed reset")
	}
}
