package traffic

import (
	tea "charm.land/bubbletea/v2"
	"context"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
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
	for range 6 {
		press(tea.KeyDown)
	}
	press(tea.KeyEnter)
	q := c.queries[len(c.queries)-1]
	if q.Group != "node" || q.Filters["program"] != "program-key" {
		t.Fatalf("program drill: %+v", q)
	}
	press(tea.KeyEnter)
	q = c.queries[len(c.queries)-1]
	if q.Group != "process" || q.Filters["node"] != "node-key" || q.Filters["program"] != "program-key" {
		t.Fatalf("node drill: %+v", q)
	}
	press(tea.KeyEscape)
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
