package traffic

import (
	"context"
	"crypto/rand"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
)

type menuOption struct{ label, value string }

type filterMenu struct {
	options []menuOption
	cursor  int
}

// MenuOpen reports whether a filter dropdown owns keyboard input.
func (m *Model) MenuOpen() bool { return m.menu != nil }

func (m *Model) filterValue() string {
	switch m.focus {
	case focusRange:
		return m.preset
	case focusLAN:
		if m.includeLAN {
			return "lan"
		}
		return "local"
	case focusOutbound:
		return m.outbound
	case focusGroup:
		return m.group
	case focusSort:
		if m.ascending {
			return m.sort + ":asc"
		}
		return m.sort + ":desc"
	}
	return ""
}

func (m *Model) openFilterMenu() {
	menu := &filterMenu{}
	switch m.focus {
	case focusRange:
		for _, v := range presets {
			menu.options = append(menu.options, menuOption{v, v})
		}
	case focusLAN:
		menu.options = []menuOption{{"Local only", "local"}, {"Include LAN", "lan"}}
	case focusOutbound:
		menu.options = []menuOption{{"Proxy", "proxy"}, {"Direct", "direct"}, {"All", "all"}}
	case focusGroup:
		choices := groups
		if _, ok := m.filters["program"]; ok {
			choices = []string{"node", "process", "source", "egress"}
		}
		for _, v := range choices {
			menu.options = append(menu.options, menuOption{groupNames[v], v})
		}
	case focusSort:
		for _, v := range columns {
			label := sortNames[v]
			menu.options = append(menu.options, menuOption{label + " ▼", v + ":desc"}, menuOption{label + " ▲", v + ":asc"})
		}
	}
	current := m.filterValue()
	for i, option := range menu.options {
		if option.value == current {
			menu.cursor = i
			break
		}
	}
	m.menu = menu
}

func (m *Model) menuKey(key string) tea.Cmd {
	menu := m.menu
	switch key {
	case "esc":
		m.menu = nil
	case "up":
		menu.cursor = max(0, menu.cursor-1)
	case "down":
		menu.cursor = min(len(menu.options)-1, menu.cursor+1)
	case "home":
		menu.cursor = 0
	case "end":
		menu.cursor = len(menu.options) - 1
	case "enter":
		value := menu.options[menu.cursor].value
		m.menu = nil
		if m.focus == focusRange && value == "Custom" {
			a, b := bounds(m.preset, time.Now(), m.from, m.to)
			m.fields = [2]string{a.Format(minuteLayout), b.Format(minuteLayout)}
			m.field = 0
			m.cursor = len(m.fields[0])
			m.editing = true
			m.formError = ""
			return nil
		}
		if value == m.filterValue() {
			return nil
		}
		switch m.focus {
		case focusRange:
			m.preset = value
		case focusLAN:
			return m.changeLAN(value == "lan")
		case focusOutbound:
			m.outbound = value
		case focusGroup:
			m.group = value
		case focusSort:
			column, direction, _ := strings.Cut(value, ":")
			m.sort, m.ascending = column, direction == "asc"
		}
		return m.reloadRanking()
	}
	return nil
}

func (m *Model) reloadRanking() tea.Cmd {
	m.offset, m.row, m.selected = 0, 0, ""
	return m.load(true)
}

func (m *Model) changeLAN(want bool) tea.Cmd {
	if m.saving || m.client == nil {
		return nil
	}
	owner := m.owner
	m.saving = true
	return func() tea.Msg {
		ctx, cancel := m.contextFor()
		defer cancel()
		ctx, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		p, err := m.client.UpdateTUIPreferences(ctx, protocol.UpdateTUIPreferencesRequest{OperationID: rand.Text(), TrafficIncludeLAN: &want})
		return saved{owner, p, err}
	}
}
