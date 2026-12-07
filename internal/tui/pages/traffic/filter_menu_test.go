package traffic

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestFilterMenuCommitsOnlyAfterConfirmation(t *testing.T) {
	c := new(exampleClient)
	m := New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.SetSize(120, 40)
	m.Update(m.SetActive(true)())
	press := func(k rune) tea.Cmd {
		_, cmd := m.Update(tea.KeyPressMsg{Code: k})
		return cmd
	}
	if cmd := press(tea.KeyRight); cmd != nil || m.focus != focusLAN || m.preset != "Today" {
		t.Fatalf("right should move to LAN without querying: focus=%d preset=%s", m.focus, m.preset)
	}
	press(tea.KeyRight)
	for _, key := range []rune{tea.KeyEnter, tea.KeyDown, tea.KeyEscape, tea.KeyEnter, tea.KeyEnter} {
		if press(key) != nil {
			t.Fatal("cancel or confirming same value requested history")
		}
	}
	if m.focus != focusOutbound || m.outbound != "proxy" {
		t.Fatalf("outbound changed to %s on cancel", m.outbound)
	}
	press(tea.KeyEnter)
	press(tea.KeyDown)
	cmd := press(tea.KeyEnter)
	if cmd == nil || m.outbound != "direct" {
		t.Fatal("confirm did not choose direct")
	}
	m.Update(cmd())
	if len(c.queries) != 2 || c.queries[1].Outbound != "direct" {
		t.Fatal(c.queries)
	}
}

func TestSortMenuStagesDirectionAndSurvivesRefresh(t *testing.T) {
	c := new(exampleClient)
	m := New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.SetSize(120, 40)
	m.Update(m.SetActive(true)())
	m.focus = focusSort
	press := func(k rune) tea.Cmd { _, cmd := m.Update(tea.KeyPressMsg{Code: k}); return cmd }
	press(tea.KeyEnter)
	press(tea.KeyUp) // Download ascending is immediately before Total descending.
	_, refresh := m.Update(tick(m.generation))
	m.Update(refresh())
	if !m.MenuOpen() || m.sort != "total" || m.ascending {
		t.Fatal("refresh applied or discarded an unconfirmed choice")
	}
	if _, accepted := m.FocusSearch(); accepted {
		t.Fatal("Ctrl+F escaped from filter menu")
	}
	cmd := press(tea.KeyEnter)
	if cmd == nil {
		t.Fatal("no history query after changing sort")
	}
	m.Update(cmd())
	q := c.queries[len(c.queries)-1]
	if q.Sort != "download" || !q.Ascending {
		t.Fatalf("wrong sort: %+v", q)
	}
	press(tea.KeyEnter)
	m.SetActive(false)
	if m.MenuOpen() {
		t.Fatal("inactive page retained an open menu")
	}
}

func TestCustomRangeMenuReopensEditorWithoutUnchangedQuery(t *testing.T) {
	c := new(exampleClient)
	m := New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.SetSize(120, 40)
	m.Update(m.SetActive(true)())
	press := func(k rune) tea.Cmd { _, cmd := m.Update(tea.KeyPressMsg{Code: k}); return cmd }
	press(tea.KeyEnter)
	for range len(presets) - 1 {
		press(tea.KeyDown)
	}
	if cmd := press(tea.KeyEnter); cmd != nil || !m.Editing() || m.MenuOpen() {
		t.Fatal("Custom should only open the date editor")
	}
	press(tea.KeyEnter)
	cmd := press(tea.KeyEnter)
	if cmd == nil {
		t.Fatal("missing initial custom query")
	}
	m.Update(cmd())
	press(tea.KeyEnter) // range menu with Custom selected
	press(tea.KeyEnter) // editor
	press(tea.KeyEnter) // To
	if cmd := press(tea.KeyEnter); cmd != nil || m.Editing() {
		t.Fatal("unchanged dates should close without querying")
	}
}

func TestCustomRangeDraftValidatesAndCancelsWithoutChangingRange(t *testing.T) {
	c := new(exampleClient)
	m := New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.SetSize(84, 26)
	m.Update(m.SetActive(true)())
	press := func(k rune) tea.Cmd { _, cmd := m.Update(tea.KeyPressMsg{Code: k}); return cmd }
	openCustom := func() { press(tea.KeyEnter); press(tea.KeyEnd); press(tea.KeyEnter) }
	replace := func(s string) {
		press(tea.KeyEnd)
		for range len(minuteLayout) {
			press(tea.KeyBackspace)
		}
		m.Update(tea.PasteMsg{Content: s})
	}
	openCustom()
	replace("2026-12-07 12:00")
	press(tea.KeyEnter)
	replace("2026-12-06 12:00")
	if cmd := press(tea.KeyEnter); cmd != nil || !m.Editing() || m.formError == "" {
		t.Fatal("invalid end time accepted")
	}
	press(tea.KeyEsc)
	if m.Editing() || m.preset != "Today" || len(c.queries) != 1 {
		t.Fatal("cancel applied draft")
	}
	openCustom()
	replace("2026-12-06 10:00")
	press(tea.KeyEnter)
	replace("2026-12-07 12:00")
	cmd := press(tea.KeyEnter)
	if cmd == nil || m.Editing() {
		t.Fatal("valid range did not apply")
	}
	m.Update(cmd())
	q := c.queries[len(c.queries)-1]
	if q.From.Format(minuteLayout) != "2026-12-06 10:00" || q.To.Format(minuteLayout) != "2026-12-07 12:00" || len(c.queries) != 2 {
		t.Fatal(q)
	}
}
