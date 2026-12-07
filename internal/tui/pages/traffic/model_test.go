package traffic

import (
	tea "charm.land/bubbletea/v2"
	"context"
	"errors"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"strconv"
	"strings"
	"testing"
	"time"
)

type exampleClient struct {
	queries []protocol.TrafficQuery
	patch   protocol.UpdateTUIPreferencesRequest
}

func (c *exampleClient) TrafficHistory(_ context.Context, q protocol.TrafficQuery) (protocol.TrafficReport, error) {
	c.queries = append(c.queries, q)
	return protocol.TrafficReport{Enabled: false, LastSample: time.Unix(4000, 0), Count: 30, Rows: []protocol.TrafficRow{{Key: q.Group + "-key", Label: q.Group + " label", TrafficBytes: protocol.TrafficBytes{Download: 100}}}}, nil
}
func (c *exampleClient) UpdateTUIPreferences(_ context.Context, r protocol.UpdateTUIPreferencesRequest) (protocol.TUIPreferences, error) {
	c.patch = r
	if r.TrafficIncludeLAN == nil {
		return protocol.TUIPreferences{}, errors.New("missing LAN preference patch")
	}
	return protocol.TUIPreferences{Revision: 1, Traffic: &protocol.TrafficPreferences{IncludeLAN: *r.TrafficIncludeLAN}}, nil
}
func TestRankingKeyboardAndDrill(t *testing.T) {
	c := new(exampleClient)
	m := New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.SetSize(90, 30)
	m.FocusFirst()
	_, _ = m.Update(m.SetActive(true)())
	press := func(k rune) {
		t.Helper()
		_, cmd := m.Update(tea.KeyPressMsg{Code: k})
		if cmd != nil {
			_, _ = m.Update(cmd())
		}
	}
	for range 7 {
		press(tea.KeyTab)
	}
	press(tea.KeyEnter)
	q := c.queries[len(c.queries)-1]
	if q.Group != "connection" || q.Filters["program"] != "program-key" || m.group != "program" {
		t.Fatalf("program detail: %+v", q)
	}
	press(tea.KeyTab)
	q = c.queries[len(c.queries)-1]
	if q.Group != "process" || q.Filters["program"] != "program-key" {
		t.Fatalf("process breakdown: %+v", q)
	}
	press(tea.KeyEscape)
	press(tea.KeyUp)
	press(tea.KeyRight)
	press(tea.KeyRight)
	for _, v := range []struct {
		sort      string
		ascending bool
	}{{"download", false}, {"download", true}, {"total", false}} {
		press(tea.KeyEnter)
		q = c.queries[len(c.queries)-1]
		if q.Sort != v.sort || q.Ascending != v.ascending || len(q.Filters) > 0 {
			t.Fatalf("sort after restore: %+v", q)
		}
	}
	press(tea.KeyPgDown)
	q = c.queries[len(c.queries)-1]
	if q.Offset != q.Limit {
		t.Fatalf("second page: %+v", q)
	}
	if !strings.Contains(m.View(), "Collection stopped") || !strings.Contains(m.View(), "Data as of") {
		t.Fatal(m.View())
	}
}

func TestSwitchLANOnlyPatchesViewAndLoadsHistory(t *testing.T) {
	c := new(exampleClient)
	m := New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.SetSize(80, 24)
	_, _ = m.Update(m.SetActive(true)())
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_, cmd = m.Update(cmd())
	m.Update(cmd())
	if !c.queries[len(c.queries)-1].IncludeLAN || c.patch.Traffic != nil || c.patch.TrafficIncludeLAN == nil || !*c.patch.TrafficIncludeLAN {
		t.Fatal(c.patch, c.queries)
	}
}

func TestPreferencesNewOwnerRestoresLowerRevision(t *testing.T) {
	m := New(nil, nil)
	m.SetPreferences(protocol.TUIPreferences{Revision: 99, Traffic: &protocol.TrafficPreferences{IncludeLAN: true}})
	m.ResetOwner()
	m.SetPreferences(protocol.TUIPreferences{Revision: 1, Traffic: &protocol.TrafficPreferences{IncludeLAN: false}})
	if strings.Contains(m.View(), "[x] Include LAN") {
		t.Fatal("previous daemon selection survived restart")
	}
}

func TestResizeKeepsSelectedAbsoluteRankAndBoundsStaleRows(t *testing.T) {
	c := new(exampleClient)
	m := New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.SetSize(100, 60)
	_, _ = m.Update(m.SetActive(true)())
	m.report.Count = 100
	m.report.Rows = nil
	for i := 0; i < 46; i++ {
		key := strconv.Itoa(i)
		m.report.Rows = append(m.report.Rows, protocol.TrafficRow{Key: key, Label: "program-" + key})
	}
	m.row = 35
	m.focus = focusRows
	m.remember()
	m.SetSize(58, 20)
	if got := strings.Count(m.View(), "\n") + 1; got > 20 {
		t.Fatalf("shrunk terminal gets %d lines before a query completes", got)
	}
	cmd := m.RefreshSize()
	if cmd == nil {
		t.Fatal("missing resized query")
	}
	if m.req.Offset+m.row != 35 || m.req.Limit != strings.Count(m.View(), "program-") || m.report.Rows[m.row].Key != "35" {
		t.Fatalf("lost selected rank: %+v, %d", m.req, m.row)
	}
	_, _ = m.Update(response{generation: m.generation, err: errors.New("query failed")})
	if v := m.View(); strings.Count(v, "\n")+1 > 20 || !strings.Contains(v, "program-35") || !strings.Contains(v, "query failed") {
		t.Fatal(v)
	}
	const nextOffset = 36 // program-35 was the final row on screen.
	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	if cmd == nil || m.req.Offset != nextOffset {
		t.Fatalf("paging after resize: %+v", m.req)
	}
}

func TestStaleReportKeepsItsOwnTrendAndTimeRange(t *testing.T) {
	m := New(nil, nil)
	m.active = true
	m.SetSize(110, 28)
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.Local)
	m.req = protocol.TrafficQuery{From: start, To: start.Add(time.Minute), Points: 2}
	report := protocol.TrafficReport{Trend: []protocol.TrafficPoint{{Minute: start.Unix(), TrafficBytes: protocol.TrafficBytes{Download: 10}}}, SaveError: "save failed"}
	m.Update(response{generation: m.generation, report: report})
	m.req.From = start.Add(time.Hour)
	m.req.To = m.req.From.Add(time.Minute)
	for _, failed := range []bool{false, true} {
		if failed {
			m.Update(response{generation: m.generation, err: errors.New("offline")})
		}
		v := m.View()
		for _, want := range []string{"2026-03-01 00:00 — 00:01", "█·", "No samples yet", "No successful save yet"} {
			if !strings.Contains(v, want) {
				t.Errorf("failed=%v: missing %q in %q", failed, want, v)
			}
		}
	}
}

func TestPollingSmallerRankingKeepsProgramUnderCursor(t *testing.T) {
	c := new(exampleClient)
	m := New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.SetSize(100, 34)
	sampleRanking(t, m, m.SetActive(true)(), "")
	_, poll := m.Update(tick(m.generation))
	sampleRanking(t, m, poll(), "disk full")
	m.focus, m.row = focusRows, len(m.report.Rows)-1
	m.remember()
	want := m.selected
	previousLimit := m.req.Limit
	_, poll = m.Update(tick(m.generation))
	if m.req.Limit >= previousLimit {
		t.Fatalf("notice did not shrink capacity %d -> %d", previousLimit, m.req.Limit)
	}
	if m.row >= len(m.report.Rows) || m.report.Rows[m.row].Key != want {
		t.Fatal("selection moved before the new report arrived")
	}
	sampleRanking(t, m, poll(), "disk full")
	_, drill := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if drill == nil || m.detail.query.Filters["program"] != want {
		t.Fatalf("opened %v instead of program %s", m.detail.query.Filters, want)
	}
}

func TestReturningToSmallerRankingKeepsSelectedProgram(t *testing.T) {
	c := new(exampleClient)
	m := New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.SetSize(100, 34)
	sampleRanking(t, m, m.SetActive(true)(), "")
	_, next := m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	sampleRanking(t, m, next(), "")
	m.focus, m.row = focusRows, len(m.report.Rows)-1
	want := m.report.Rows[m.row].Key
	_, drill := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(drill())
	_, back := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if !m.loaded || m.report.Rows[m.row].Key != want {
		t.Fatal("parent selection was lost")
	}
	sampleRanking(t, m, back(), "disk full")
	if got := m.report.Rows[m.row].Key; got != want {
		t.Fatalf("returned to %q instead of selected program %q", got, want)
	}
}

// sampleRanking returns the requested page from a stable ranking in each group.
func sampleRanking(t *testing.T, m *Model, msg tea.Msg, warning string) {
	t.Helper()
	v := msg.(response)
	v.report.Count = 200
	v.report.SaveError = warning
	v.report.Rows = nil
	for i := range m.req.Limit {
		key := m.req.Group + "-" + strconv.Itoa(i+m.req.Offset)
		v.report.Rows = append(v.report.Rows, protocol.TrafficRow{Key: key, Label: key})
	}
	m.Update(v)
}

func TestPagingMovesPastVisibleWindowWhenNoticeShrinksTable(t *testing.T) {
	for _, key := range []rune{tea.KeyPgDown, tea.KeyPgUp} {
		t.Run(tea.KeyPressMsg{Code: key}.String(), func(t *testing.T) {
			c := new(exampleClient)
			m := New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
			m.SetSize(58, 20)
			sampleRanking(t, m, m.SetActive(true)(), "")
			m.focus = focusRows
			m.offset = m.req.Limit
			sampleRanking(t, m, m.load(true)(), "")
			m.row = len(m.report.Rows) - 1
			m.remember()
			m.err = "query failed"
			m.report.SampleError = "offline"
			m.report.SaveError = "disk full"
			capacity := min(m.req.Limit, m.pageLimit())
			if capacity >= len(m.report.Rows)-1 {
				t.Fatal("not enough notices for scenario")
			}
			firstVisible := m.offset + m.row - capacity + 1
			want := firstVisible + capacity
			if key == tea.KeyPgUp {
				want = max(0, firstVisible-capacity)
			}
			_, cmd := m.Update(tea.KeyPressMsg{Code: key})
			if cmd == nil || m.req.Offset != want {
				t.Fatalf("page offset %d, want %d", m.req.Offset, want)
			}
		})
	}
}

func TestOpeningRankKeepsParentGroupingAndArrowReturnsToRange(t *testing.T) {
	c := new(exampleClient)
	m := New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.SetSize(90, 30)
	m.Update(m.SetActive(true)())
	m.focus = focusRows
	_, open := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if open == nil || m.group != "program" || len(m.req.Filters) != 0 {
		t.Fatalf("opening details changed the ranking to %s, filters %v", m.group, m.req.Filters)
	}
	m.Update(open())
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	for range 3 {
		m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	}
	if m.focus != focusRange {
		t.Errorf("returned to filter %d", m.focus)
	}
}
