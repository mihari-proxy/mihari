// Package traffic presents the daemon's sampled traffic history.
package traffic

import (
	"context"
	"crypto/rand"
	"maps"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

// Client is the authenticated local history and view-preference boundary.
type Client interface {
	TrafficHistory(context.Context, protocol.TrafficQuery) (protocol.TrafficReport, error)
	UpdateTUIPreferences(context.Context, protocol.UpdateTUIPreferencesRequest) (protocol.TUIPreferences, error)
}

var groups = []string{"program", "node", "source", "egress"}
var outbounds = []string{"proxy", "direct", "all"}
var columns = []string{"name", "upload", "download", "total"}

const (
	focusRange = iota
	focusLAN
	focusOutbound
	focusGroup
	focusSort
	focusSearch
	focusHeader
	focusRows
)

type navigation struct {
	group, sort                string
	ascending                  bool
	filters                    map[string]string
	labels                     map[string]string
	focus, column, row, offset int
	selected, search           string
	searchCursor               int
}

// Model owns the selections and displayed page of ranked results.
type Model struct {
	navigation
	client                                                        Client
	contextFor                                                    func() (context.Context, context.CancelFunc)
	cancel                                                        context.CancelFunc
	generation                                                    uint64
	sizeDirty                                                     bool
	req, reportedQuery                                            protocol.TrafficQuery
	report                                                        protocol.TrafficReport
	err, formError                                                string
	stack                                                         []navigation
	preset, outbound                                              string
	includeLAN, saving, editing, focused, active, loading, loaded bool
	searching, rankingPending                                     bool
	prefRevision, owner                                           uint64
	from, to                                                      time.Time
	fields                                                        [2]string
	field, cursor, width, height                                  int
	theme                                                         ui.Theme
}

type response struct {
	generation uint64
	report     protocol.TrafficReport
	err        error
}

func (r response) DiagnosticPage() ui.PageID { return ui.PageTraffic }
func (r response) Err() error                { return r.err }

type tick uint64

func (tick) DiagnosticPage() ui.PageID { return ui.PageTraffic }

type saved struct {
	owner uint64
	prefs protocol.TUIPreferences
	err   error
}

func (saved) DiagnosticPage() ui.PageID { return ui.PageTraffic }
func (s saved) Err() error              { return s.err }

// New constructs the initial local-only program ranking.
func New(c Client, factory func() (context.Context, context.CancelFunc)) *Model {
	return &Model{
		client: c, contextFor: factory, preset: "Today", outbound: "proxy", theme: ui.DefaultTheme(),
		navigation: navigation{group: "program", sort: "total", filters: map[string]string{}, labels: map[string]string{}},
	}
}
func (m *Model) ID() ui.PageID { return ui.PageTraffic }
func (m *Model) pageLimit() int {
	_, _, height := m.summaryLayout(m.height - len(m.filterLines()) - 4)
	return min(100, rankingCapacity(height))
}

func (m *Model) SetSize(w, h int) {
	// The shell supplies the outer pane size and pads the content on each side.
	w = max(1, w-2)
	if m.width == w && m.height == h {
		return
	}
	m.width, m.height = w, h
	m.sizeDirty = true
	limit := m.pageLimit()
	m.alignRanking(limit)
	for i := range m.stack {
		m.stack[i].alignPage(limit)
	}
}

func (n *navigation) alignPage(limit int) {
	rank := n.offset + n.row
	n.offset = rank / limit * limit
	n.row = rank % limit
}

// alignRanking preserves the absolute rank and its matching cached rows until
// the next page arrives.
func (m *Model) alignRanking(limit int) {
	old := m.offset
	m.alignPage(limit)
	first := m.offset - old
	if first >= 0 && first < len(m.report.Rows) {
		m.report.Rows = m.report.Rows[first:min(len(m.report.Rows), first+limit)]
	} else if len(m.report.Rows) > 0 {
		m.report = protocol.TrafficReport{}
		m.loaded = false
	}
}

// RefreshSize requests a page and trend sized for the terminal after resize.
func (m *Model) RefreshSize() tea.Cmd {
	if !m.active || !m.sizeDirty {
		return nil
	}
	return m.load(false)
}
func (m *Model) SetContentFocused(v bool) { m.focused = v }
func (m *Model) FocusFirst() {
	m.focus = focusRange
	m.searching = false
}
func (m *Model) Editing() bool { return m.editing }
func (m *Model) HelpMode() string {
	if m.editing {
		return ui.ModeTrafficRange
	}
	if m.searching {
		return ui.ModeSearch
	}
	return ""
}
func (m *Model) FooterHints() string { return ui.RenderFooter(m.ID(), m.HelpMode(), ui.FooterOpt{}) }
func (m *Model) SetPreferences(p protocol.TUIPreferences) {
	if m.saving || p.Revision < m.prefRevision {
		return
	}
	m.prefRevision = p.Revision
	m.includeLAN = p.Traffic != nil && p.Traffic.IncludeLAN
}

// ResetOwner invalidates reads and preference replies from a previous daemon.
func (m *Model) ResetOwner() {
	m.SetActive(false)
	m.owner++
	m.prefRevision = 0
	m.includeLAN = false
	m.saving = false
	m.loaded = false
	m.report = protocol.TrafficReport{}
	m.rankingPending = false
	m.searching = false
	m.req = protocol.TrafficQuery{}
	m.reportedQuery = protocol.TrafficQuery{}
	m.err = ""
	m.navigation = navigation{group: "program", sort: "total", filters: map[string]string{}, labels: map[string]string{}}
	m.stack = nil
}

// SetActive fetches only while the page belongs to the active shell.
func (m *Model) SetActive(v bool) tea.Cmd {
	if m.active == v {
		return nil
	}
	m.active = v
	if !v {
		m.invalidate()
		m.searching = false
		m.editing = false
		return nil
	}
	return m.load(true)
}
func (m *Model) invalidate() {
	m.generation++
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.loading = false
}
func (m *Model) load(clear bool) tea.Cmd {
	m.invalidate()
	limit := m.pageLimit()
	if clear {
		m.err = ""
		m.loaded = false
		m.rankingPending = false
		m.report = protocol.TrafficReport{}
	}
	// Notices can shrink either the current page or a restored parent page.
	if m.row >= limit {
		m.alignRanking(limit)
	}
	if !m.active || m.client == nil {
		return nil
	}
	from, to := bounds(m.preset, time.Now(), m.from, m.to)
	q := protocol.TrafficQuery{
		From: from, To: to, Group: m.group, Sort: m.sort, Ascending: m.ascending,
		Filters: maps.Clone(m.filters), Offset: m.offset, Limit: limit,
		IncludeLAN: m.includeLAN, Outbound: m.outbound, Search: strings.TrimSpace(m.search),
	}
	// Reserve a lane for the exact period next to the sparkline. Each
	// rendered cell represents all samples in its time bucket.
	textWidth := max(1, m.width-4)
	q.Points = max(1, min(200, textWidth-7))
	if alongside := q.Points - 3 - ui.VisibleWidth(displayPeriod(q)); alongside >= 12 {
		q.Points = alongside
	}
	ctx, cancel := m.contextFor()
	m.sizeDirty = false
	m.req = q
	m.loading = true
	m.cancel = cancel
	gen := m.generation
	return func() tea.Msg {
		defer cancel()
		queryCtx, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		r, e := m.client.TrafficHistory(queryCtx, q)
		return response{gen, r, e}
	}
}
func (m *Model) Update(msg tea.Msg) (ui.Page, tea.Cmd) {
	switch v := msg.(type) {
	case response:
		if !m.active || v.generation != m.generation {
			return m, nil
		}
		m.loading = false
		m.cancel = nil
		if v.err != nil {
			m.err = v.err.Error()
		} else {
			m.loaded = true
			m.rankingPending = false
			m.err = ""
			m.report = v.report
			m.reportedQuery = m.req
			if m.offset > 0 && m.offset >= v.report.Count {
				m.offset = max(0, (v.report.Count-1)/m.req.Limit*m.req.Limit)
				return m, m.load(true)
			}
			m.row = max(0, min(m.row, len(m.report.Rows)-1))
			for i, r := range m.report.Rows {
				if r.Key == m.selected {
					m.row = i
					break
				}
			}
		}
		gen := m.generation
		return m, tea.Tick(5*time.Second, func(time.Time) tea.Msg { return tick(gen) })
	case tick:
		if m.active && uint64(v) == m.generation {
			return m, m.load(false)
		}
	case searchTick:
		if m.active && uint64(v) == m.generation {
			return m, m.load(false)
		}
		return m, nil
	case saved:
		if m.owner != v.owner {
			return m, nil
		}
		m.saving = false
		if v.err != nil {
			m.err = v.err.Error()
			return m, nil
		}
		m.SetPreferences(v.prefs)
		m.offset = 0
		return m, m.load(true)
	}
	if m.editing {
		return m, m.edit(msg)
	}
	if k, ok := msg.(tea.KeyPressMsg); ok && (k.String() == "ctrl+f" || (k.String() == "/" && m.focus != focusSearch)) {
		m.FocusSearch()
		return m, nil
	}
	if m.focus == focusSearch {
		return m, m.editSearch(msg)
	}
	if k, ok := msg.(tea.KeyPressMsg); ok {
		return m, m.key(k.String())
	}
	return m, nil
}
func cycle(values []string, value string, delta int) string {
	return values[(slices.Index(values, value)+delta+len(values))%len(values)]
}
func (m *Model) key(key string) tea.Cmd {
	switch key {
	case "esc":
		if len(m.stack) > 0 {
			m.navigation = m.stack[len(m.stack)-1]
			m.stack = m.stack[:len(m.stack)-1]
			return m.load(true)
		}
		return func() tea.Msg { return ui.FocusRailMsg{} }
	case "down", "up", "tab", "shift+tab":
		step := 1
		if key == "up" || key == "shift+tab" {
			step = -1
		}
		if m.focus == focusRows && key != "tab" && key != "shift+tab" && m.row+step >= 0 {
			m.row = min(m.row+step, max(0, len(m.report.Rows)-1))
			m.remember()
			return nil
		}
		if key == "tab" || key == "shift+tab" {
			m.focus = (m.focus + step + focusRows + 1) % (focusRows + 1)
		} else {
			m.focus = max(0, min(focusRows, m.focus+step))
		}
		if m.focus == focusSearch {
			m.FocusSearch()
		}
	case "pgdown", "pgup":
		if !m.loaded {
			return nil
		}
		step := min(m.req.Limit, m.pageLimit())
		first, _ := m.rankingWindow(step)
		start := m.offset + first
		if key == "pgup" {
			step = -step
		}
		at := max(0, start+step)
		if at == start || at >= m.report.Count {
			return nil
		}
		m.offset = at
		m.row = 0
		m.selected = ""
		m.focus = focusRows
		return m.load(true)
	case "left", "right", "enter", "space":
		step := 1
		if key == "left" {
			step = -1
		}
		switch m.focus {
		case focusHeader:
			if key == "left" || key == "right" {
				m.column = (m.column + step + len(columns)) % len(columns)
				return nil
			}
			if key != "enter" {
				return nil
			}
			target := columns[m.column]
			if m.sort != target {
				m.sort = target
				m.ascending = false
			} else if !m.ascending {
				m.ascending = true
			} else {
				m.sort = "total"
				m.ascending = false
			}
		case focusRows:
			if key == "enter" {
				return m.drill()
			}
			return nil
		case focusRange:
			p := cycle(presets, m.preset, step)
			if m.preset == "Custom" && key == "enter" {
				p = "Custom"
			}
			if p == "Custom" {
				a, b := bounds(m.preset, time.Now(), m.from, m.to)
				m.fields = [2]string{a.Format(minuteLayout), b.Format(minuteLayout)}
				m.field = 0
				m.cursor = len(m.fields[0])
				m.editing = true
				m.formError = ""
				return nil
			}
			m.preset = p
		case focusLAN:
			if m.saving || m.client == nil {
				return nil
			}
			owner := m.owner
			want := !m.includeLAN
			m.saving = true
			return func() tea.Msg {
				ctx, cancel := m.contextFor()
				defer cancel()
				ctx, stop := context.WithTimeout(ctx, 10*time.Second)
				defer stop()
				p, e := m.client.UpdateTUIPreferences(ctx, protocol.UpdateTUIPreferencesRequest{OperationID: rand.Text(), TrafficIncludeLAN: &want})
				return saved{owner, p, e}
			}
		case focusOutbound:
			m.outbound = cycle(outbounds, m.outbound, step)
		case focusGroup:
			choices := groups
			if _, ok := m.filters["program"]; ok {
				choices = []string{"node", "process", "source", "egress"}
			}
			m.group = cycle(choices, m.group, step)
		case focusSort:
			m.sort = cycle(columns, m.sort, step)
			m.ascending = false
		}
		m.offset = 0
		m.row = 0
		m.selected = ""
		return m.load(true)
	}
	return nil
}
func (m *Model) remember() {
	if m.row < len(m.report.Rows) {
		m.selected = m.report.Rows[m.row].Key
	}
}
func (m *Model) drill() tea.Cmd {
	if !m.loaded || m.row >= len(m.report.Rows) || m.group == "process" {
		return nil
	}
	if _, set := m.filters[m.group]; set {
		return nil
	}
	m.remember()
	r := m.report.Rows[m.row]
	m.stack = append(m.stack, m.navigation)
	m.search, m.searchCursor = "", 0
	m.filters = maps.Clone(m.filters)
	m.labels = maps.Clone(m.labels)
	m.filters[m.group] = r.Key
	m.labels[m.group] = r.Label
	if _, ok := m.filters["program"]; ok {
		if _, ok := m.filters["node"]; ok {
			m.group = "process"
		} else {
			m.group = "node"
		}
	} else {
		m.group = "program"
	}
	m.row = 0
	m.offset = 0
	m.selected = ""
	m.focus = focusRows
	return m.load(true)
}
func (m *Model) edit(msg tea.Msg) tea.Cmd {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case "esc":
			m.editing = false
			return nil
		case "tab", "shift+tab", "up", "down":
			m.field = 1 - m.field
			m.cursor = len(m.fields[m.field])
			return nil
		case "enter":
			if m.field == 0 {
				m.field = 1
				m.cursor = len(m.fields[1])
				return nil
			}
			a, e := time.ParseInLocation(minuteLayout, m.fields[0], time.Local)
			b, f := time.ParseInLocation(minuteLayout, m.fields[1], time.Local)
			if e != nil || f != nil || b.Before(a) {
				m.formError = "Enter ordered local dates as YYYY-MM-DD HH:MM"
				return nil
			}
			m.from, m.to = a, b
			m.preset = "Custom"
			m.offset = 0
			m.row = 0
			m.selected = ""
			m.editing = false
			return m.load(true)
		}
	}
	v, c, _, cmd := ui.EditTextField(m.fields[m.field], m.cursor, msg, 16)
	m.fields[m.field] = v
	m.cursor = c
	return cmd
}
