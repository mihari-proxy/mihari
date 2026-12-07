package ui

import (
	"strings"
	"unicode/utf8"
)

// KeyScope is the catalog grouping for a shortcut: global, per-page, or overlay mode.
type KeyScope uint8

const (
	// ScopeGlobal is a shell-wide shortcut (rail jump, help, quit).
	ScopeGlobal KeyScope = iota
	// ScopePage is a shortcut handled by one rail or Setup page.
	ScopePage
	// ScopeMode is a shortcut for an overlay such as search, form, or confirmation.
	ScopeMode
)

const (
	// ModeTrafficFilter identifies an open Stats filter dropdown.
	ModeTrafficFilter = "traffic-filter"
	// ModeTrafficRange identifies the custom date editor on the Stats page.
	ModeTrafficRange = "traffic-range"
	// ModeTrafficDetail identifies a sampled usage breakdown.
	ModeTrafficDetail = "traffic-detail"
	// ModeTrafficBreakdown displays aggregate rows without connection inspection.
	ModeTrafficBreakdown = "traffic-breakdown"
	// ModeSearch is the in-page filter field on searchable pages.
	ModeSearch    = "search"
	ModeDetail    = "detail"
	ModeColumns   = "columns"
	ModeRouting   = "routing"
	ModeForm      = "form"
	ModePortsEdit = "ports-edit"
	// ModePanelMenu identifies Web GUI lifecycle actions for the selected panel.
	ModePanelMenu = "panel-menu"
	// ModeLoggingEdit identifies numeric Logging settings text input.
	ModeLoggingEdit = "logging-edit"
	// ModeLoggingLevel identifies the inline logging level selector.
	ModeLoggingLevel = "logging-level"
	// ModeLoggingApplying identifies a submitted logging level change.
	ModeLoggingApplying = "logging-applying"
	// ModeLogFilter identifies the Logs page display-level multi-select dialog.
	ModeLogFilter = "log-filter"
	// ModeExportLogs identifies the shared log export overlay.
	ModeExportLogs = "export-logs"
	ModeConfirm    = "confirm"
	ModeSetup      = "setup"
	// ModeSubscriptionInput identifies an editable subscription form field.
	ModeSubscriptionInput = "subscription-input"
	// ModeSubscriptionSubmit identifies the subscription form Save control.
	ModeSubscriptionSubmit = "subscription-submit"
	ModeSubscriptionCycle  = "subscription-cycle"
	// ModeSubscriptionAction identifies an immediately applied detail action.
	ModeSubscriptionAction = "subscription-action"
	// ModeSubscriptionActionWaiting allows closing without replaying an action.
	ModeSubscriptionActionWaiting = "subscription-action-waiting"
	ModeSubscriptionSaving        = "subscription-saving"
	ModeSubscriptionUnknown       = "subscription-unknown"
	ModeSubscriptionWaiting       = "subscription-waiting"
	ModeSubscriptionConfirm       = "subscription-confirm"
)

// KeyBinding is one shortcut in a page or mode. Identity is (Scope, Page, Mode, Keys),
// not the key itself: the same physical key may mean different things on different pages.
type KeyBinding struct {
	Keys    []string
	Display string
	Label   string
	Footer  string // empty = help-only
	Scope   KeyScope
	Page    PageID
	Mode    string
}

// FooterOpt selects state-dependent footer recipes.
type FooterOpt struct {
	WebGUIAvailable bool
}

// Catalog returns every currently bound shortcut. Identity is (Scope, Page, Mode, Keys);
// the same physical key may appear more than once with different labels.
func Catalog() []KeyBinding {
	return []KeyBinding{
		{Keys: []string{"f4"}, Display: "F4", Label: "open page settings", Footer: "F4 settings", Scope: ScopeGlobal},
		{Keys: []string{"f2"}, Display: "F2", Label: "diagnostic history and error details", Footer: "F2 details", Scope: ScopeGlobal},
		{Keys: []string{"up", "down"}, Display: "↑/↓", Label: "select a routing mode", Footer: "↑/↓ select", Scope: ScopeMode, Mode: ModeRouting},
		{Keys: []string{"enter"}, Display: "Enter", Label: "apply the selected mode", Footer: "Enter apply", Scope: ScopeMode, Mode: ModeRouting},
		{Keys: []string{"esc"}, Display: "Esc", Label: "cancel mode selection", Footer: "Esc cancel", Scope: ScopeMode, Mode: ModeRouting},
		{Keys: []string{"1", "2", "3", "4", "5", "6", "7", "8", "9"}, Display: "1–9", Label: "jump to a rail page outside text input", Scope: ScopeGlobal},
		{Keys: []string{"?"}, Display: "?", Label: "this help", Footer: "? help", Scope: ScopeGlobal},
		{Keys: []string{"q"}, Display: "q", Label: "quit outside text input", Footer: "q quit", Scope: ScopeGlobal},
		{Keys: []string{"ctrl+c"}, Display: "Ctrl+C", Label: "quit always", Scope: ScopeGlobal},
		{Keys: []string{"up", "down"}, Display: "↑/↓", Label: "select a rail page", Footer: "↑/↓ page", Scope: ScopeGlobal},
		{Keys: []string{"enter"}, Display: "Enter", Label: "open the selected page from the rail", Footer: "Enter open", Scope: ScopeGlobal},
		{Keys: []string{"esc"}, Display: "Esc", Label: "return to the rail, close a dialog, or step back in Setup", Footer: "Esc back", Scope: ScopeGlobal},
		{Keys: []string{"tab"}, Display: "Tab", Label: "move between form fields, dialog buttons, and page controls", Scope: ScopeGlobal},

		{Keys: []string{"esc"}, Display: "Esc", Label: "return to the rail", Scope: ScopePage, Page: PageOverview},

		{Keys: []string{"enter"}, Display: "Enter", Label: "change Mode, open GLOBAL, expand a group, select a node, or Locate the current selection", Footer: "Enter expand", Scope: ScopePage, Page: PageProxies},
		{Keys: []string{"t"}, Display: "t", Label: "test the focused node", Footer: "t test", Scope: ScopePage, Page: PageProxies},
		{Keys: []string{"ctrl+t"}, Display: "Ctrl+T", Label: "test all", Footer: "Ctrl+T test all", Scope: ScopePage, Page: PageProxies},
		{Keys: []string{"up", "down", "left", "right"}, Display: "↑/↓/←/→", Label: "move; at a group header, → focuses Locate and ← returns to the header", Scope: ScopePage, Page: PageProxies},
		{Keys: []string{"pgup", "pgdown"}, Display: "PgUp/PgDn", Label: "page through groups and node cards", Scope: ScopePage, Page: PageProxies},

		{Keys: []string{"/"}, Display: "/", Label: "search the ranking from page content", Footer: "/ search · Ctrl+F", Scope: ScopePage, Page: PageTraffic},
		{Keys: []string{"ctrl+f"}, Display: "Ctrl+F", Label: "focus search from the rail or page content", Scope: ScopePage, Page: PageTraffic},
		{Keys: []string{"up", "down", "tab", "shift+tab"}, Display: "↑/↓ · Tab", Label: "select a control, column header or data row", Scope: ScopePage, Page: PageTraffic},
		{Keys: []string{"left", "right"}, Display: "←/→", Label: "move between filters or ranking columns", Scope: ScopePage, Page: PageTraffic},
		{Keys: []string{"enter"}, Display: "Enter", Label: "open a filter, sort a column or inspect a row", Footer: "Enter select", Scope: ScopePage, Page: PageTraffic},
		{Keys: []string{"up", "down"}, Display: "↑/↓", Label: "highlight a filter option", Footer: "↑/↓ option", Scope: ScopeMode, Page: PageTraffic, Mode: ModeTrafficFilter},
		{Keys: []string{"enter"}, Display: "Enter", Label: "choose the highlighted option", Footer: "Enter choose", Scope: ScopeMode, Page: PageTraffic, Mode: ModeTrafficFilter},
		{Keys: []string{"esc"}, Display: "Esc", Label: "cancel and return to the filter", Footer: "Esc cancel", Scope: ScopeMode, Page: PageTraffic, Mode: ModeTrafficFilter},
		{Keys: []string{"tab", "shift+tab", "left", "right"}, Display: "Tab / ←/→", Label: "switch between connections and usage breakdowns", Footer: "Tab view", Scope: ScopeMode, Page: PageTraffic, Mode: ModeTrafficDetail},
		{Keys: []string{"up", "down", "pgup", "pgdown"}, Display: "↑/↓ · PgUp/PgDn", Label: "select or page through entries", Footer: "↑/↓ select", Scope: ScopeMode, Page: PageTraffic, Mode: ModeTrafficDetail},
		{Keys: []string{"enter"}, Display: "Enter", Label: "inspect a sampled connection", Footer: "Enter inspect", Scope: ScopeMode, Page: PageTraffic, Mode: ModeTrafficDetail},
		{Keys: []string{"esc"}, Display: "Esc", Label: "return to ranking", Footer: "Esc back", Scope: ScopeMode, Page: PageTraffic, Mode: ModeTrafficDetail},
		{Keys: []string{"home", "end"}, Display: "Home/End", Label: "highlight the first or last option", Footer: "Home/End first/last", Scope: ScopeMode, Page: PageTraffic, Mode: ModeTrafficFilter},
		{Keys: []string{"tab", "shift+tab", "up", "down"}, Display: "Tab/↑/↓", Label: "switch date field", Footer: "Tab field", Scope: ScopeMode, Page: PageTraffic, Mode: ModeTrafficRange},
		{Keys: []string{"enter"}, Display: "Enter", Label: "advance to the end date or apply the range", Footer: "Enter next/apply", Scope: ScopeMode, Page: PageTraffic, Mode: ModeTrafficRange},
		{Keys: []string{"esc"}, Display: "Esc", Label: "discard range changes", Footer: "Esc cancel", Scope: ScopeMode, Page: PageTraffic, Mode: ModeTrafficRange},
		{Keys: []string{"pgup", "pgdown"}, Display: "PgUp/PgDn", Label: "previous or next ranking page", Footer: "PgUp/PgDn page", Scope: ScopePage, Page: PageTraffic},
		{Keys: []string{"/"}, Display: "/", Label: "search from page content", Footer: "/ search · Ctrl+F", Scope: ScopePage, Page: PageConnections},
		{Keys: []string{"ctrl+f"}, Display: "Ctrl+F", Label: "focus search from the rail or page content", Scope: ScopePage, Page: PageConnections},
		{Keys: []string{"x"}, Display: "x", Label: "close the focused connection", Footer: "x close", Scope: ScopePage, Page: PageConnections},
		{Keys: []string{"p"}, Display: "p", Label: "pause or resume", Footer: "p pause", Scope: ScopePage, Page: PageConnections},
		{Keys: []string{"enter"}, Display: "Enter", Label: "open details or activate a control", Footer: "Enter details", Scope: ScopePage, Page: PageConnections},
		{Keys: []string{"ctrl+x"}, Display: "Ctrl+X", Label: "close all active connections", Scope: ScopePage, Page: PageConnections},
		{Keys: []string{"tab"}, Display: "Tab", Label: "move between controls", Scope: ScopePage, Page: PageConnections},
		{Keys: []string{"up", "down", "left", "right"}, Display: "↑/↓/←/→", Label: "move", Scope: ScopePage, Page: PageConnections},
		{Keys: []string{"pgup", "pgdown"}, Display: "PgUp/PgDn", Label: "page through the focused list", Scope: ScopePage, Page: PageConnections},

		{Keys: []string{"/"}, Display: "/", Label: "search from page content", Footer: "/ search · Ctrl+F", Scope: ScopePage, Page: PageRules},
		{Keys: []string{"ctrl+f"}, Display: "Ctrl+F", Label: "focus search from the rail or page content", Scope: ScopePage, Page: PageRules},
		{Keys: []string{"r"}, Display: "r", Label: "reload", Footer: "r reload", Scope: ScopePage, Page: PageRules},
		{Keys: []string{"u"}, Display: "u", Label: "update the focused provider", Footer: "u update", Scope: ScopePage, Page: PageRules},
		{Keys: []string{"ctrl+u"}, Display: "Ctrl+U", Label: "update all providers", Footer: "Ctrl+U update all", Scope: ScopePage, Page: PageRules},
		{Keys: []string{"enter"}, Display: "Enter", Label: "open details or activate a control", Footer: "Enter details", Scope: ScopePage, Page: PageRules},
		{Keys: []string{"up", "down", "left", "right"}, Display: "↑/↓/←/→", Label: "move", Scope: ScopePage, Page: PageRules},
		{Keys: []string{"pgup", "pgdown"}, Display: "PgUp/PgDn", Label: "page through the focused list", Scope: ScopePage, Page: PageRules},

		{Keys: []string{"/"}, Display: "/", Label: "search from page content", Footer: "/ search · Ctrl+F", Scope: ScopePage, Page: PageLogs},
		{Keys: []string{"ctrl+f"}, Display: "Ctrl+F", Label: "focus search from the rail or page content", Scope: ScopePage, Page: PageLogs},
		{Keys: []string{"p"}, Display: "p", Label: "pause or resume", Footer: "p pause", Scope: ScopePage, Page: PageLogs},
		{Keys: []string{"w"}, Display: "w", Label: "wrap", Footer: "w wrap", Scope: ScopePage, Page: PageLogs},
		{Keys: []string{"G"}, Display: "G", Label: "jump to newest", Footer: "G newest", Scope: ScopePage, Page: PageLogs},
		{Keys: []string{"e"}, Display: "e", Label: "export logs", Footer: "e export", Scope: ScopePage, Page: PageLogs},
		{Keys: []string{"enter"}, Display: "Enter", Label: "open details or activate a control", Footer: "Enter details", Scope: ScopePage, Page: PageLogs},
		{Keys: []string{"up", "down", "left", "right"}, Display: "↑/↓/←/→", Label: "move", Scope: ScopePage, Page: PageLogs},
		{Keys: []string{"pgup", "pgdown"}, Display: "PgUp/PgDn", Label: "page through the focused list; G resumes following", Scope: ScopePage, Page: PageLogs},

		{Keys: []string{"enter"}, Display: "Enter", Label: "details", Footer: "Enter details", Scope: ScopePage, Page: PageSubscriptions},
		{Keys: []string{"a"}, Display: "a", Label: "add", Footer: "a add", Scope: ScopePage, Page: PageSubscriptions},
		{Keys: []string{"space"}, Display: "Space", Label: "enable or disable", Footer: "Space toggle", Scope: ScopePage, Page: PageSubscriptions},
		{Keys: []string{"p"}, Display: "p", Label: "cycle mode", Footer: "p mode", Scope: ScopePage, Page: PageSubscriptions},
		{Keys: []string{"r"}, Display: "r", Label: "refresh", Footer: "r refresh", Scope: ScopePage, Page: PageSubscriptions},
		{Keys: []string{"ctrl+r"}, Display: "Ctrl+R", Label: "refresh all", Footer: "Ctrl+R refresh all", Scope: ScopePage, Page: PageSubscriptions},
		{Keys: []string{"u"}, Display: "u", Label: "activate", Footer: "u use", Scope: ScopePage, Page: PageSubscriptions},
		{Keys: []string{"d"}, Display: "d", Label: "delete", Footer: "d delete", Scope: ScopePage, Page: PageSubscriptions},
		{Keys: []string{"up", "down"}, Display: "↑/↓", Label: "move", Scope: ScopePage, Page: PageSubscriptions},

		{Keys: []string{"up", "down", "k", "j"}, Display: "↑/↓", Label: "select a panel", Footer: "↑/↓ panel", Scope: ScopePage, Page: PageWebGUI},
		{Keys: []string{"tab", "shift+tab", "left", "right"}, Display: "Tab/Shift+Tab/←/→", Label: "move between panel actions", Footer: "Tab move", Scope: ScopePage, Page: PageWebGUI},
		{Keys: []string{"enter"}, Display: "Enter", Label: "activate the focused action", Footer: "Enter activate", Scope: ScopePage, Page: PageWebGUI},
		{Keys: []string{"space"}, Display: "Space", Label: "set default", Footer: "Space set default", Scope: ScopePage, Page: PageWebGUI},
		{Keys: []string{"o"}, Display: "o", Label: "open", Footer: "o open", Scope: ScopePage, Page: PageWebGUI},
		{Keys: []string{"i"}, Display: "i", Label: "install", Footer: "i install", Scope: ScopePage, Page: PageWebGUI},
		{Keys: []string{"u"}, Display: "u", Label: "update", Footer: "u update", Scope: ScopePage, Page: PageWebGUI},
		{Keys: []string{"r"}, Display: "r", Label: "reinstall", Footer: "r reinstall", Scope: ScopePage, Page: PageWebGUI},
		{Keys: []string{"x", "d"}, Display: "x / d", Label: "uninstall", Footer: "x uninstall", Scope: ScopePage, Page: PageWebGUI},
		{Keys: []string{"b"}, Display: "b", Label: "rollback", Footer: "b rollback", Scope: ScopePage, Page: PageWebGUI},

		{Keys: []string{"enter"}, Display: "Enter", Label: "activate the focused row", Footer: "Enter activate", Scope: ScopePage, Page: PageSystem},
		{Keys: []string{"up", "down"}, Display: "↑/↓", Label: "move", Scope: ScopePage, Page: PageSystem},

		{Keys: []string{"up", "down"}, Display: "↑/↓", Label: "select a level", Footer: "↑/↓ level", Scope: ScopeMode, Mode: ModeLogFilter},
		{Keys: []string{"space"}, Display: "Space", Label: "toggle the selected level or Select all", Footer: "Space toggle", Scope: ScopeMode, Mode: ModeLogFilter},
		{Keys: []string{"enter"}, Display: "Enter", Label: "apply selected levels", Footer: "Enter apply", Scope: ScopeMode, Mode: ModeLogFilter},
		{Keys: []string{"esc"}, Display: "Esc", Label: "discard level selection", Footer: "Esc cancel", Scope: ScopeMode, Mode: ModeLogFilter},
		{Display: "type", Label: "filter the list", Footer: "Type to filter", Scope: ScopeMode, Mode: ModeSearch},
		{Keys: []string{"left", "right"}, Display: "←/→", Label: "move cursor", Footer: "←/→ cursor", Scope: ScopeMode, Mode: ModeSearch},
		{Keys: []string{"up", "down"}, Display: "↑/↓", Label: "leave the field", Footer: "↑/↓ leave", Scope: ScopeMode, Mode: ModeSearch},
		{Keys: []string{"esc"}, Display: "Esc", Label: "finish search", Footer: "Esc done", Scope: ScopeMode, Mode: ModeSearch},

		{Keys: []string{"enter", "esc"}, Display: "Enter / Esc", Label: "close", Footer: "Enter/Esc close", Scope: ScopeMode, Mode: ModeDetail},
		{Keys: []string{"up", "down"}, Display: "↑/↓", Label: "scroll", Footer: "↑/↓ scroll", Scope: ScopePage, Page: PageConnections, Mode: ModeDetail},
		{Keys: []string{"up", "down"}, Display: "↑/↓", Label: "scroll", Footer: "↑/↓ scroll", Scope: ScopePage, Page: PageTraffic, Mode: ModeDetail},
		{Keys: []string{"up", "down", "pgup", "pgdown", "home", "end"}, Display: "↑/↓ PgUp/PgDn Home/End", Label: "scroll rule details", Footer: "↑/↓ PgUp/PgDn scroll", Scope: ScopePage, Page: PageRules, Mode: ModeDetail},
		{Keys: []string{"up", "down", "tab", "shift+tab"}, Display: "↑/↓ Tab", Label: "choose an action", Footer: "↑/↓ choose", Scope: ScopePage, Page: PageWebGUI, Mode: ModePanelMenu},
		{Keys: []string{"enter"}, Display: "Enter", Label: "apply the selected action", Footer: "Enter apply", Scope: ScopePage, Page: PageWebGUI, Mode: ModePanelMenu},
		{Keys: []string{"esc"}, Display: "Esc", Label: "close the menu", Footer: "Esc close", Scope: ScopePage, Page: PageWebGUI, Mode: ModePanelMenu},

		{Keys: []string{"up", "down"}, Display: "↑/↓", Label: "move", Footer: "↑/↓ column", Scope: ScopeMode, Mode: ModeColumns},
		{Keys: []string{"space"}, Display: "Space", Label: "toggle", Footer: "Space toggle", Scope: ScopeMode, Mode: ModeColumns},
		{Keys: []string{"enter"}, Display: "Enter", Label: "save", Footer: "Enter save", Scope: ScopeMode, Mode: ModeColumns},
		{Keys: []string{"esc"}, Display: "Esc", Label: "cancel", Footer: "Esc cancel", Scope: ScopeMode, Mode: ModeColumns},

		{Keys: []string{"tab", "shift+tab"}, Display: "Tab / Shift+Tab", Label: "move between fields", Footer: "Tab/Shift+Tab fields", Scope: ScopeMode, Mode: ModeForm},
		{Keys: []string{"enter"}, Display: "Enter", Label: "next or save", Footer: "Enter next/save", Scope: ScopeMode, Mode: ModeForm},
		{Keys: []string{"esc"}, Display: "Esc", Label: "cancel", Footer: "Esc cancel", Scope: ScopeMode, Mode: ModeForm},
		{Keys: []string{"tab", "shift+tab", "up", "down"}, Display: "Tab/Shift+Tab/↑/↓", Label: "move between fields and actions", Footer: "Tab/↑/↓ fields", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionAction},
		{Keys: []string{"enter"}, Display: "Enter", Label: "apply action immediately", Footer: "Enter apply now", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionAction},
		{Keys: []string{"pgup", "pgdown"}, Display: "PgUp/PgDn", Label: "scroll details", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionAction},
		{Keys: []string{"esc"}, Display: "Esc", Label: "close; discard unsaved settings", Footer: "Esc close", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionAction},
		{Keys: []string{"esc"}, Display: "Esc", Label: "close; does not cancel the action", Footer: "Esc close (does not cancel the action)", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionActionWaiting},
		{Keys: []string{"pgup", "pgdown"}, Display: "PgUp/PgDn", Label: "scroll details", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionActionWaiting},
		{Display: "Wait", Label: "Saving... No form input is accepted.", Footer: "Saving...", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionSaving},
		{Keys: []string{"tab", "shift+tab", "up", "down"}, Display: "Tab/Shift+Tab/↑/↓", Label: "move between fields", Footer: "Tab/↑/↓ fields", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionInput},
		{Keys: []string{"enter"}, Display: "Enter", Label: "next field", Footer: "Enter next", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionInput},
		{Keys: []string{"pgup", "pgdown"}, Display: "PgUp/PgDn", Label: "scroll details", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionInput},
		{Keys: []string{"esc"}, Display: "Esc", Label: "cancel", Footer: "Esc cancel", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionInput},
		{Keys: []string{"tab", "shift+tab", "up", "down"}, Display: "Tab/Shift+Tab/↑/↓", Label: "move between fields", Footer: "Tab/↑/↓ fields", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionSubmit},
		{Keys: []string{"enter"}, Display: "Enter", Label: "save changes", Footer: "Enter save", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionSubmit},
		{Keys: []string{"pgup", "pgdown"}, Display: "PgUp/PgDn", Label: "scroll details", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionSubmit},
		{Keys: []string{"esc"}, Display: "Esc", Label: "cancel", Footer: "Esc cancel", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionSubmit},
		{Keys: []string{"up", "down"}, Display: "↑/↓", Label: "move between fields", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeForm},
		{Keys: []string{"pgup", "pgdown"}, Display: "PgUp/PgDn", Label: "scroll details", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeForm},
		{Keys: []string{"left", "right", "space"}, Display: "←/→/Space", Label: "cycle draft value", Footer: "←/→/Space cycle", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionCycle},
		{Keys: []string{"pgup", "pgdown"}, Display: "PgUp/PgDn", Label: "scroll details", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionCycle},
		{Keys: []string{"tab", "shift+tab", "up", "down"}, Display: "Tab/↑/↓", Label: "move between fields", Footer: "Tab/↑/↓ fields", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionCycle},
		{Keys: []string{"enter"}, Display: "Enter", Label: "next field", Footer: "Enter next", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionCycle},
		{Keys: []string{"esc"}, Display: "Esc", Label: "cancel", Footer: "Esc cancel", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionCycle},
		{Keys: []string{"enter"}, Display: "Enter", Label: "confirm before submitting again", Footer: "Enter submit again", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionUnknown},
		{Keys: []string{"esc"}, Display: "Esc", Label: "close; does not cancel the save", Footer: "Esc close", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionUnknown},
		{Keys: []string{"esc"}, Display: "Esc", Label: "close; does not cancel the save", Footer: "Esc close (does not cancel the save)", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionWaiting},
		{Keys: []string{"left", "right", "tab"}, Display: "←/→/Tab", Label: "choose; Cancel is selected by default", Footer: "←/→ choose", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionConfirm},
		{Keys: []string{"enter"}, Display: "Enter", Label: "confirm selection", Footer: "Enter confirm", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionConfirm},
		{Keys: []string{"esc"}, Display: "Esc", Label: "cancel", Footer: "Esc cancel", Scope: ScopeMode, Page: PageSubscriptions, Mode: ModeSubscriptionConfirm},

		{Display: "type", Label: "edit the address", Footer: "Type address", Scope: ScopeMode, Mode: ModePortsEdit},
		{Keys: []string{"enter"}, Display: "Enter", Label: "apply", Footer: "Enter apply", Scope: ScopeMode, Mode: ModePortsEdit},
		{Keys: []string{"esc"}, Display: "Esc", Label: "cancel", Footer: "Esc cancel", Scope: ScopeMode, Mode: ModePortsEdit},

		{Display: "type", Label: "edit the value", Footer: "Type value", Scope: ScopeMode, Mode: ModeLoggingEdit},
		{Keys: []string{"left", "right"}, Display: "←/→", Label: "select a logging level", Footer: "←/→ select", Scope: ScopeMode, Mode: ModeLoggingLevel},
		{Keys: []string{"enter"}, Display: "Enter", Label: "apply the selected level", Footer: "Enter apply", Scope: ScopeMode, Mode: ModeLoggingLevel},
		{Keys: []string{"esc"}, Display: "Esc", Label: "discard the selected level", Footer: "Esc cancel", Scope: ScopeMode, Mode: ModeLoggingLevel},
		{Display: "Wait", Label: "Applying… Editing is locked until the request finishes.", Footer: "Applying…", Scope: ScopeMode, Mode: ModeLoggingApplying},
		{Keys: []string{"enter"}, Display: "Enter", Label: "apply", Footer: "Enter apply", Scope: ScopeMode, Mode: ModeLoggingEdit},
		{Keys: []string{"esc"}, Display: "Esc", Label: "cancel", Footer: "Esc cancel", Scope: ScopeMode, Mode: ModeLoggingEdit},

		{Keys: []string{"up", "down", "tab", "shift+tab"}, Display: "↑/↓ / Tab", Label: "select a field; while editing Range, change mode", Footer: "↑/↓ fields", Scope: ScopeMode, Mode: ModeExportLogs},
		{Keys: []string{"enter"}, Display: "Enter", Label: "edit or apply a field; activate Export to export", Footer: "Enter edit", Scope: ScopeMode, Mode: ModeExportLogs},
		{Keys: []string{"esc"}, Display: "Esc", Label: "confirm discarding an edit, cancel export, or close", Footer: "Esc cancel", Scope: ScopeMode, Mode: ModeExportLogs},

		{Keys: []string{"tab", "shift+tab", "left", "right"}, Display: "Tab / ←/→", Label: "toggle Confirm / Cancel", Scope: ScopeMode, Mode: ModeConfirm},
		{Keys: []string{"enter"}, Display: "Enter", Label: "activate the selected button", Scope: ScopeMode, Mode: ModeConfirm},
		{Keys: []string{"esc"}, Display: "Esc", Label: "cancel", Scope: ScopeMode, Mode: ModeConfirm},

		{Keys: []string{"tab", "shift+tab"}, Display: "Tab / Shift+Tab", Label: "move between fields", Footer: "Tab fields", Scope: ScopePage, Page: PageSetup},
		{Keys: []string{"enter"}, Display: "Enter", Label: "continue", Footer: "Enter continue", Scope: ScopePage, Page: PageSetup},
		{Keys: []string{"esc"}, Display: "Esc", Label: "previous step, or cancel on the first step", Footer: "Esc back", Scope: ScopePage, Page: PageSetup},
		{Keys: []string{"ctrl+c"}, Display: "Ctrl+C", Label: "quit always", Footer: "Ctrl+C quit", Scope: ScopePage, Page: PageSetup},
		{Keys: []string{"s"}, Display: "s", Label: "skip GeoIP", Scope: ScopePage, Page: PageSetup},
		{Keys: []string{"q"}, Display: "q", Label: "quit on non-text steps", Scope: ScopePage, Page: PageSetup},
		{Keys: []string{"?"}, Display: "?", Label: "this help on non-text steps", Scope: ScopePage, Page: PageSetup},
	}
}

func footerTokens(keep func(KeyBinding) bool) []string {
	var out []string
	seen := map[string]bool{}
	for _, b := range Catalog() {
		if b.Footer == "" || seen[b.Footer] || !keep(b) {
			continue
		}
		seen[b.Footer] = true
		out = append(out, b.Footer)
	}
	return out
}

func joinFooter(parts []string) string {
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			clean = append(clean, p)
		}
	}
	return strings.Join(clean, "  ")
}

func globalFooterToken(display string) string {
	for _, b := range Catalog() {
		if b.Scope == ScopeGlobal && b.Display == display {
			return b.Footer
		}
	}
	return ""
}

func helpQuitTokens() []string {
	return []string{globalFooterToken("?"), globalFooterToken("q")}
}

// RenderRailFooter builds the one-line shortcut hint shown while the rail has focus.
func RenderRailFooter() string {
	tokens := footerTokens(func(b KeyBinding) bool {
		return b.Scope == ScopeGlobal && (b.Footer == "↑/↓ page" || b.Footer == "Enter open")
	})
	return joinFooter(append([]string{globalFooterToken("F2")}, append(tokens, helpQuitTokens()...)...))
}

// RenderFooter builds the one-line shortcut hint for a page and overlay mode.
// Empty mode is the page default. FooterOpt selects state-dependent recipes such
// as Web GUI availability.
func RenderFooter(page PageID, mode string, opt FooterOpt) string {
	return joinFooter([]string{globalFooterToken("F2"), renderPageFooter(page, mode, opt)})
}

func renderPageFooter(page PageID, mode string, opt FooterOpt) string {
	helpQuit := helpQuitTokens()
	escBack := globalFooterToken("Esc")
	switch mode {
	case ModeSubscriptionInput, ModeSubscriptionSubmit, ModeSubscriptionSaving, ModeSubscriptionCycle, ModeSubscriptionUnknown, ModeSubscriptionWaiting, ModeSubscriptionConfirm, ModeSubscriptionAction, ModeSubscriptionActionWaiting:
		return joinFooter(footerTokens(func(b KeyBinding) bool { return b.Mode == mode }))
	case ModeSearch, ModeLogFilter, ModeTrafficFilter, ModeTrafficRange, ModeTrafficDetail, ModeTrafficBreakdown:
		tokens := footerTokens(func(b KeyBinding) bool {
			return modeBinding(b, mode) && (b.Page == "" || b.Page == page)
		})
		return joinFooter(tokens)
	case ModeDetail, ModeColumns, ModePortsEdit, ModeRouting, ModePanelMenu:
		tokens := footerTokens(func(b KeyBinding) bool {
			return modeBinding(b, mode) && (b.Page == "" || b.Page == page)
		})
		return joinFooter(append(tokens, helpQuit...))
	case ModeForm:
		return joinFooter(footerTokens(func(b KeyBinding) bool { return b.Mode == ModeForm }))
	case ModeLoggingEdit, ModeLoggingLevel, ModeLoggingApplying:
		return joinFooter(footerTokens(func(b KeyBinding) bool { return b.Mode == mode }))
	case ModeExportLogs:
		return joinFooter(footerTokens(func(b KeyBinding) bool { return b.Mode == ModeExportLogs }))
	default:
		if page == PageSetup {
			return joinFooter(footerTokens(func(b KeyBinding) bool {
				return b.Scope == ScopePage && b.Page == PageSetup && b.Footer != ""
			}))
		}
		if page == PageWebGUI && !opt.WebGUIAvailable {
			return joinFooter(append([]string{escBack}, helpQuit...))
		}
		if page == PageWebGUI {
			tokens := footerTokens(func(b KeyBinding) bool {
				return b.Page == page && b.Mode == "" && (b.Display == "↑/↓" || b.Display == "Tab/Shift+Tab/←/→" || b.Display == "Enter" || b.Display == "o")
			})
			return joinFooter(append(append([]string{escBack}, tokens...), helpQuit...))
		}
		tokens := footerTokens(func(b KeyBinding) bool {
			return b.Scope == ScopePage && b.Page == page && b.Mode == ""
		})
		return joinFooter(append(append([]string{escBack}, tokens...), helpQuit...))
	}
}

var (
	FooterRail          = RenderRailFooter()
	FooterContent       = RenderFooter(PageOverview, "", FooterOpt{})
	FooterOverview      = FooterContent
	FooterProxies       = RenderFooter(PageProxies, "", FooterOpt{})
	FooterConnections   = RenderFooter(PageConnections, "", FooterOpt{})
	FooterRules         = RenderFooter(PageRules, "", FooterOpt{})
	FooterLogs          = RenderFooter(PageLogs, "", FooterOpt{})
	FooterSubscriptions = RenderFooter(PageSubscriptions, "", FooterOpt{})
	FooterWebGUI        = RenderFooter(PageWebGUI, "", FooterOpt{})
	FooterWebGUIActions = RenderFooter(PageWebGUI, "", FooterOpt{WebGUIAvailable: true})
	FooterSystem        = RenderFooter(PageSystem, "", FooterOpt{})
	FooterSearchMode    = RenderFooter(PageConnections, ModeSearch, FooterOpt{})
	FooterDetailMode    = RenderFooter(PageConnections, ModeDetail, FooterOpt{})
	FooterColumnsMode   = RenderFooter(PageConnections, ModeColumns, FooterOpt{})
	FooterPortsEdit     = RenderFooter(PageSystem, ModePortsEdit, FooterOpt{})
	// FooterLoggingEdit is the footer rendered while editing numeric Logging settings.
	FooterLoggingEdit = RenderFooter(PageSystem, ModeLoggingEdit, FooterOpt{})
	FormHelp          = RenderFooter(PageSubscriptions, ModeForm, FooterOpt{})
	SetupFooter       = RenderFooter(PageSetup, "", FooterOpt{})
)

// RenderHelp builds the scrollable help body ordered as Global, optional current
// mode, then current page only.
func RenderHelp(active PageID, mode string) string {
	cat := Catalog()
	var b strings.Builder
	write := func(title string, rows []KeyBinding) {
		if len(rows) == 0 {
			return
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(title)
		b.WriteString(":\n")
		width := 8
		for _, row := range rows {
			if n := utf8.RuneCountInString(row.Display); n > width {
				width = n
			}
		}
		seen := map[string]bool{}
		for _, row := range rows {
			key := row.Display + "\t" + row.Label
			if seen[key] {
				continue
			}
			seen[key] = true
			pad := width - utf8.RuneCountInString(row.Display)
			b.WriteString("  ")
			b.WriteString(row.Display)
			b.WriteString(strings.Repeat(" ", pad+2))
			b.WriteString(row.Label)
			b.WriteString("\n")
		}
	}

	subscriptionOverlay := active == PageSubscriptions && (mode == ModeForm || strings.HasPrefix(mode, "subscription-"))
	write("Global", filter(cat, func(x KeyBinding) bool {
		return x.Scope == ScopeGlobal && (!subscriptionOverlay || x.Display == "Ctrl+C" || x.Display == "F2")
	}))

	if mode != "" && mode != ModeSetup {
		write("This mode · "+modeTitle(mode), filter(cat, func(x KeyBinding) bool {
			if !modeBinding(x, mode) {
				return false
			}
			return x.Page == "" || x.Page == active
		}))
	}

	if !subscriptionOverlay {
		write("This page · "+PageLabel(active), filter(cat, func(x KeyBinding) bool {
			return x.Scope == ScopePage && x.Page == active && x.Mode == ""
		}))
	}

	return strings.TrimRight(b.String(), "\n")
}

// modeBinding shares navigation hints between the two ranking detail tabs.
func modeBinding(b KeyBinding, mode string) bool {
	if mode == ModeTrafficBreakdown && b.Mode == ModeTrafficDetail {
		return b.Footer != "Enter inspect"
	}
	return b.Mode == mode
}

// modeTitle supplies the heading for a contextual shortcut group.
func modeTitle(mode string) string {
	switch mode {
	case ModeTrafficDetail, ModeTrafficBreakdown:
		return "Usage details"
	case ModeTrafficFilter:
		return "Filter options"
	case ModeTrafficRange:
		return "Custom time range"
	case ModeRouting:
		return "Routing Mode"
	case ModePanelMenu:
		return "Panel management"
	case ModeSearch:
		return "Search"
	case ModeDetail:
		return "Detail"
	case ModeColumns:
		return "Columns"
	case ModeLogFilter:
		return "Log levels"
	case ModeForm:
		return "Form"
	case ModeSubscriptionInput:
		return "Subscription field"
	case ModeSubscriptionSubmit:
		return "Save changes"
	case ModeSubscriptionCycle:
		return "Cycle field"
	case ModeSubscriptionAction:
		return "Subscription action"
	case ModeSubscriptionActionWaiting:
		return "Subscription action pending"
	case ModeSubscriptionSaving:
		return "Saving"
	case ModeSubscriptionUnknown:
		return "Save outcome unknown"
	case ModeSubscriptionWaiting:
		return "Checking save"
	case ModeSubscriptionConfirm:
		return "Confirm save"
	case ModePortsEdit:
		return "Ports edit"
	case ModeLoggingEdit:
		return "Logging edit"
	case ModeLoggingLevel:
		return "Logging level"
	case ModeLoggingApplying:
		return "Applying logging level"
	case ModeExportLogs:
		return "Export logs"
	case ModeConfirm:
		return "Confirm"
	case ModeSetup:
		return "Setup"
	default:
		return mode
	}
}

func filter(in []KeyBinding, keep func(KeyBinding) bool) []KeyBinding {
	out := make([]KeyBinding, 0, len(in))
	for _, item := range in {
		if keep(item) {
			out = append(out, item)
		}
	}
	return out
}
