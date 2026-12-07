package traffic

import (
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

type searchTick uint64

func (searchTick) DiagnosticPage() ui.PageID { return ui.PageTraffic }

// FocusSearch moves the caret to the end of the current ranking's query.
func (m *Model) FocusSearch() (tea.Cmd, bool) {
	if m.detail != nil || m.editing || m.MenuOpen() {
		return nil, false
	}
	m.searching = true
	m.focus = focusSearch
	m.searchCursor = ui.TextCursorEnd(m.search)
	return nil, true
}

func (m *Model) searchBar() string {
	return ui.RenderSearchBar(m.theme, m.search, ui.SearchPlaceholder, m.searching || (m.focused && m.focus == focusSearch), m.searchCursor, max(1, m.width-4))
}

func (m *Model) editSearch(msg tea.Msg) tea.Cmd {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case "esc":
			if !m.searching {
				return m.key("esc")
			}
			m.searching = false
			return nil
		case "up":
			m.searching = false
			m.focus = focusRange
			return nil
		case "shift+tab":
			m.searching = false
			m.focus = focusSort
			return nil
		case "down", "tab":
			m.searching = false
			m.focus = focusHeader
			return nil
		}
	}
	value, cursor, handled, cmd := ui.EditTextField(m.search, m.searchCursor, msg, 256)
	if !handled {
		return nil
	}
	// Suppress terminal control characters from keyboard and clipboard input.
	strip := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, s)
	}
	before := string([]rune(value)[:cursor])
	m.searchCursor = ui.TextCursorEnd(strip(before))
	m.searching = true
	previous := strings.TrimSpace(m.search)
	m.search = strip(value)
	if previous == strings.TrimSpace(m.search) {
		return cmd
	}
	m.offset, m.row, m.selected = 0, 0, ""
	m.invalidate()
	m.rankingPending = true
	m.report.Rows = nil
	m.report.Count = 0
	m.err = ""
	m.loading = m.active
	gen := searchTick(m.generation)
	return tea.Tick(200*time.Millisecond, func(time.Time) tea.Msg { return gen })
}
