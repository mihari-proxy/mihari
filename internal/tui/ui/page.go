package ui

import tea "charm.land/bubbletea/v2"

type PageID string

// OpenPageSettingsMsg opens the shared settings dialog for the current page.
type OpenPageSettingsMsg struct{ Page PageID }

const (
	PageOverview      PageID = "overview"
	PageProxies       PageID = "proxies"
	PageConnections   PageID = "connections"
	PageTraffic       PageID = "traffic-history"
	PageRules         PageID = "rules"
	PageLogs          PageID = "logs"
	PageSubscriptions PageID = "subscriptions"
	PageWebGUI        PageID = "web-gui"
	PageSystem        PageID = "system"
	PageSetup         PageID = "setup"
)

var railPages = []PageID{
	PageOverview,
	PageProxies,
	PageConnections,
	PageTraffic,
	PageRules,
	PageLogs,
	PageSubscriptions,
	PageWebGUI,
	PageSystem,
}

func RailPages() []PageID { return append([]PageID(nil), railPages...) }

type Page interface {
	ID() PageID
	SetSize(width, height int)
	FocusFirst()
	Update(tea.Msg) (Page, tea.Cmd)
	View() string
}

// SearchFocusable allows the shell to enter a page query from the navigation rail.
// A false result means a page-owned dialog must retain focus.
type SearchFocusable interface {
	FocusSearch() (tea.Cmd, bool)
}
