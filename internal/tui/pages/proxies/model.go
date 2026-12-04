package proxies

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	lipgloss "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/diagnostics"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

const proxyBarMaxWidth = 28

type Client interface {
	SelectProxy(context.Context, string, protocol.ProxySelectionRequest) (protocol.MutationResult, error)
	DelayProxy(context.Context, string, protocol.DelayTestRequest) (protocol.DelayResult, error)
}

type DelayKind uint8

const (
	DelayUntested DelayKind = iota
	DelayTesting
	DelayValue
	DelayTimeout
	DelayFailed
	DelayInvalid
)

type DelayState struct {
	Kind         DelayKind
	Milliseconds uint16
	TestedAt     time.Time
}

type Model struct {
	ui.SnapshotClock
	snapshotStates         map[string]ui.SnapshotState
	sharedRefresh          func(bool) tea.Cmd
	concurrencyChanged     bool
	preferences            protocol.ProxyPreferences
	contextFactory         func() (context.Context, context.CancelFunc)
	delayTasks             map[string]*delayTask
	autoQueued             map[string]bool
	autoSeen               map[string]bool
	autoEnabled, autoDirty bool
	autoObscured           bool
	autoIdentity           delayIdentity
	routing                routingUI
	groupsRevision         *uint64
	groupsSubscription     string
	groupsFresh            bool
	client                 Client
	newOperationID         func() string
	groups                 []protocol.ProxyGroup
	expanded               map[string]bool
	focus                  FocusID
	delays                 map[string]DelayState
	queue                  []string
	inFlight               map[string]uint64
	delayTestGen           uint64
	pending                map[FocusID]bool
	lastError              string
	loadError              string
	lastSuccess            time.Time
	contentFocused         bool
	width                  int
	height                 int
	scrollY                int // top visible content line (viewport origin)
	theme                  ui.Theme
	now                    time.Time // delay-test spinner clock
	delaySpinning          bool
	delaySpinGen           uint64
}

type selectionResultMsg struct {
	warnings     protocol.WarningOutcome
	group        string
	node         string
	err          error
	routing      bool
	epoch        uint64
	subscription string
}

// Err implements the shell's action-outcome contract so proxy selections are
// classified Succeeded/Failed in the Recent operations ledger.
func (m selectionResultMsg) Err() error { return m.err }

var _ interface{ Err() error } = selectionResultMsg{}

type delayResultMsg struct {
	cancelled bool
	node      string
	delay     uint16
	err       error
	gen       uint64
}

// delaySpinTickMsg advances braille frames while any node is DelayTesting.
type delaySpinTickMsg struct {
	t   time.Time
	gen uint64
}

type startDelaySpinMsg struct{ gen uint64 }

const delaySpinInterval = 100 * time.Millisecond

func New(client Client, newOperationID func() string) *Model {
	if newOperationID == nil {
		newOperationID = defaultOperationID
	}
	return &Model{
		delayTasks: make(map[string]*delayTask), autoQueued: make(map[string]bool),
		preferences: protocol.TUIPreferences{}.EffectiveProxies(),
		client:      client, newOperationID: newOperationID,
		expanded: make(map[string]bool), delays: make(map[string]DelayState), inFlight: make(map[string]uint64), pending: make(map[FocusID]bool),
		theme: ui.DefaultTheme(),
	}
}

func (m *Model) ID() ui.PageID { return ui.PageProxies }

// SetContentFocused reports whether the root shell has given keyboard focus to this page.
func (m *Model) SetContentFocused(focused bool) { m.contentFocused = focused }

func (m *Model) SetSize(width, height int) {
	m.autoDirty = true
	m.width, m.height = width, height
	m.ensureFocusVisible()
}

// FocusFirst resets stale focus before selecting the page's first available control.
func (m *Model) FocusFirst() {
	m.autoDirty = true
	m.focus = FocusID{}
	if m.routing.available {
		m.routing.focus = 0
		m.scrollY = 0
		return
	}
	if len(m.groups) > 0 {
		m.focus = FocusID{Group: m.groups[0].Name}
	}
	m.scrollY = 0
	m.ensureFocusVisible()
}

func (m *Model) SetGroups(groups protocol.ProxyGroups) {
	metadataChanged := !m.groupsFresh || m.loadError != "" || m.groupsSubscription != groups.SubscriptionID ||
		(m.groupsRevision == nil) != (groups.Revision == nil) ||
		(m.groupsRevision != nil && groups.Revision != nil && *m.groupsRevision != *groups.Revision)
	m.loadError = ""
	m.groupsFresh = true
	if m.lastError == "Candidates unavailable; wait for a successful refresh" {
		m.lastError = ""
	}
	if metadataChanged {
		m.groupsRevision = nil
		if groups.Revision != nil {
			revision := *groups.Revision
			m.groupsRevision = &revision
		}
		m.groupsSubscription = groups.SubscriptionID
	}
	if !metadataChanged && slices.EqualFunc(m.groups, groups.Groups, func(a, b protocol.ProxyGroup) bool {
		return a.Name == b.Name && a.Type == b.Type && a.Now == b.Now && a.TestURL == b.TestURL &&
			slices.Equal(a.All, b.All) && sameProxyNodes(a.Nodes, b.Nodes)
	}) {
		return
	}
	m.autoDirty = true
	m.groups = append([]protocol.ProxyGroup(nil), groups.Groups...)
	for index := range m.groups {
		m.groups[index].All = append([]string(nil), groups.Groups[index].All...)
		m.groups[index].Nodes = nil
		seen := make(map[string]bool)
		for _, node := range groups.Groups[index].Nodes {
			if !seen[node.Name] {
				m.groups[index].Nodes = append(m.groups[index].Nodes, node)
				seen[node.Name] = true
			}
		}
	}
	if m.groupIndex(m.focus.Group) < 0 {
		m.FocusFirst()
		return
	}
	if m.focus.Node != "" {
		group := m.groups[m.groupIndex(m.focus.Group)]
		if nodeIndex(group.Nodes, m.focus.Node) < 0 {
			m.focus = FocusID{Group: group.Name}
		}
	}
	m.ensureFocusVisible()
}

// Stored nodes retain the first occurrence of each name. Avoid rebuilding when
// an incoming snapshot differs only by occurrences the page already ignores.
func sameProxyNodes(current, incoming []protocol.ProxyNode) bool {
	if slices.Equal(current, incoming) {
		return true
	}
	if len(incoming) <= len(current) {
		return false
	}
	seen := make(map[string]bool, len(current))
	index := 0
	for _, node := range incoming {
		if seen[node.Name] {
			continue
		}
		if index >= len(current) || current[index] != node {
			return false
		}
		seen[node.Name] = true
		index++
	}
	return index == len(current)
}

// Update applies page results and keyboard events, including local-only Locate navigation.
func (m *Model) Update(message tea.Msg) (ui.Page, tea.Cmd) {
	switch typed := message.(type) {
	case ui.PageResultMsg:
		if typed.Page == ui.PageProxies {
			return m.Update(typed.Result)
		}
		return m, nil
	case routingResultMsg:
		m.routingResult(typed)
		return m, nil
	case selectionResultMsg:
		m.autoDirty = true
		if typed.routing && (!m.routing.available || typed.epoch != m.routing.epoch || typed.subscription != m.routing.status.SubscriptionID) {
			return m, nil
		}
		delete(m.pending, FocusID{Group: typed.group, Node: typed.node})
		if typed.routing {
			m.InvalidateGroups()
		}
		if typed.err != nil {
			m.lastError = ui.ProxySelectFailed
			return m, nil
		}
		m.lastError = ""
		if typed.routing {
			// The next authoritative snapshot owns selection display. A later
			// panel change may already have superseded this completed request.
			return m, nil
		}
		if index := m.groupIndex(typed.group); index >= 0 {
			m.groups[index].Now = typed.node
		}
		return m, nil
	case delayResultMsg:
		if gen, ok := m.inFlight[typed.node]; !ok || gen != typed.gen {
			return m, nil
		}
		delete(m.inFlight, typed.node)
		task := m.delayTasks[typed.node]
		delete(m.delayTasks, typed.node)
		if task != nil {
			task.cancel()
			if task.cancelled {
				return m, m.delayCmds()
			}
		}
		if typed.err == nil {
			m.delays[typed.node] = DelayState{Kind: DelayValue, Milliseconds: typed.delay, TestedAt: time.Now()}
		} else {
			m.delays[typed.node] = DelayState{Kind: classifyDelayError(typed.err)}
		}
		return m, m.delayCmds()
	case startDelaySpinMsg:
		if typed.gen != m.delaySpinGen || !m.hasTesting() {
			if typed.gen == m.delaySpinGen {
				m.delaySpinning = false
			}
			return m, nil
		}
		return m, tea.Tick(delaySpinInterval, func(t time.Time) tea.Msg {
			return proxyResult(delaySpinTickMsg{t: t, gen: typed.gen})
		})
	case delaySpinTickMsg:
		if typed.gen != m.delaySpinGen {
			return m, nil
		}
		m.now = typed.t
		if !m.hasTesting() {
			m.delaySpinning = false
			return m, nil
		}
		return m, tea.Tick(delaySpinInterval, func(t time.Time) tea.Msg {
			return proxyResult(delaySpinTickMsg{t: t, gen: typed.gen})
		})
	}
	key, ok := message.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	m.autoDirty = true
	if handled, cmd := m.routingKey(key.String()); handled {
		return m, cmd
	}
	if key.String() == "pgup" || key.String() == "pgdown" {
		direction := 1
		if key.String() == "pgup" {
			direction = -1
		}
		m.movePage(direction)
		return m, nil
	}
	if key.String() == "ctrl+t" {
		return m, m.testAll()
	}
	if key.String() == "esc" {
		// Esc always returns to the rail; arrows stay inside this page.
		return m, func() tea.Msg { return ui.FocusRailMsg{} }
	}
	if m.focus.Node == "" {
		switch key.String() {
		case "enter":
			if m.focus.Locate {
				m.locateCurrent()
			} else if m.groupIndex(m.focus.Group) >= 0 {
				m.expanded[m.focus.Group] = !m.expanded[m.focus.Group]
				m.ensureFocusVisible()
			}
		case "left", "right":
			if m.groupIndex(m.focus.Group) >= 0 {
				m.focus.Locate = key.String() == "right"
				m.ensureFocusVisible()
			}
		case "up", "down":
			m.move(key.String())
		}
		return m, nil
	}
	switch key.String() {
	case "left", "right", "up", "down":
		m.move(key.String())
	case "enter":
		return m, m.selectFocused()
	case "t":
		return m, m.testFocused()
	}
	return m, nil
}

func (m *Model) View() string {
	if m.routing.open {
		return m.routingView()
	}
	header := m.routingHeader()
	if len(m.groups) == 0 {
		if m.loadError != "" && !m.lastSuccess.IsZero() {
			lines, _, _ := m.buildContent(false)
			return strings.Join(append(header, lines...), "\n")
		}
		inner := ui.FullSectionInner(m.width)
		body := m.theme.Muted.Render(m.snapshotPlaceholder("proxies", ui.NoProxyGroups))
		if m.loadError != "" {
			body = m.theme.Danger.Render("Unable to load proxy groups") + "\n" + m.loadError + "\n" + m.theme.Muted.Render("Waiting for automatic retry")
		}
		return strings.Join(append(header, ui.RenderBorderedSection(m.theme, ui.ProxiesSectionTitle, ansi.Wrap(body, ui.SectionTextWidth(inner), ""), inner)), "\n")
	}
	lines, _, _ := m.buildContent(false)
	height := m.height
	if height > 0 {
		height = max(1, height-len(header))
	}
	return strings.Join(append(header, ui.SliceLines(lines, m.scrollY, height)...), "\n")
}

// buildContent renders the full page as terminal lines and reports the inclusive
// line range of the keyboard focus target (end exclusive). Each proxy group is
// a bordered section; expanded node cards sit inside the parent section body.
// focusWholeGroup includes all candidates and the bottom border for explicit jumps.
func (m *Model) buildContent(focusWholeGroup bool) (lines []string, focusStart, focusEnd int) {
	return m.buildRenderedContent(focusWholeGroup, nil, nil)
}

// buildContentWithTargets records rendered positions for page navigation.
func (m *Model) buildContentWithTargets(focusWholeGroup bool, targets *[]pageTarget) (lines []string, focusStart, focusEnd int) {
	return m.buildRenderedContent(focusWholeGroup, targets, nil)
}

func (m *Model) buildVisibleContent(focusWholeGroup bool, visible *[]string) (lines []string, focusStart, focusEnd int) {
	return m.buildRenderedContent(focusWholeGroup, nil, visible)
}

// buildRenderedContent shares layout geometry between navigation and lazy tests.
func (m *Model) buildRenderedContent(focusWholeGroup bool, targets *[]pageTarget, visible *[]string) (lines []string, focusStart, focusEnd int) {
	focusStart, focusEnd = -1, -1
	viewportEnd := m.scrollY + max(0, m.height-len(m.routingHeader()))
	if m.loadError != "" {
		body := "Refresh failed\n" + m.loadError + "\nShowing last available data. Retrying automatically."
		if !m.lastSuccess.IsZero() {
			body = "Last updated " + m.lastSuccess.Local().Format("15:04:05") + fmt.Sprintf(" · %ds ago\n", max(0, int(time.Since(m.lastSuccess).Seconds()))) + body
		}
		inner := ui.FullSectionInner(m.width)
		section := ui.RenderBorderedSection(m.theme, "Stale data", ansi.Wrap(body, ui.SectionTextWidth(inner), ""), inner)
		lines = append(lines, strings.Split(m.theme.Warning.Render(section), "\n")...)
	}
	if m.lastError != "" {
		lines = append(lines, m.theme.Danger.Render(m.lastError))
	}
	inner := ui.FullSectionInner(m.width)
	textW := ui.SectionTextWidth(inner)
	for _, group := range m.groups {
		if visible != nil && len(lines)+1 >= m.scrollY && len(lines)+1 < viewportEnd {
			*visible = append(*visible, group.Now)
		}
		groupFocused := m.focus.Group == group.Name && m.focus.Node == "" && (!m.routing.available || m.routing.focus < 0)
		header := m.renderGroupHeader(group, textW, groupFocused)

		bodyLines := []string{header}
		if targets != nil {
			*targets = append(*targets, pageTarget{focus: FocusID{Group: group.Name}, start: len(lines), end: len(lines) + 2})
		}
		if m.loadError != "" {
			var tested time.Time
			for _, node := range group.Nodes {
				if stamp := m.delays[node.Name].TestedAt; stamp.After(tested) {
					tested = stamp
				}
			}
			if !tested.IsZero() {
				bodyLines = append(bodyLines, m.theme.Muted.Render("Last tested "+tested.Local().Format("15:04:05")))
			}
		}
		// Body-relative line of the group header (0). After section wrap, this
		// maps to sectionLines[1] (after the top border).
		groupBodyLine := 0
		nodeFocusBodyStart := -1
		nodeFocusBodyEnd := -1

		if m.expanded[group.Name] {
			columns := m.columnsFor(textW)
			barWidth := min(proxyBarMaxWidth, max(18, textW/columns-1))
			for start := 0; start < len(group.Nodes); start += columns {
				bars := make([]string, 0, columns)
				rowHeight := 0
				rowHasFocus := false
				for i := start; i < min(start+columns, len(group.Nodes)); i++ {
					node := group.Nodes[i]
					bars = append(bars, m.renderNode(group, node, barWidth))
					rowHeight = max(rowHeight, lipgloss.Height(bars[len(bars)-1]))
					if m.focus == (FocusID{Group: group.Name, Node: node.Name}) {
						rowHasFocus = true
					}
				}
				// Each row follows its tallest card, including wrapped metadata.
				for i, bar := range bars {
					if lipgloss.Height(bar) < rowHeight {
						bars[i] = m.renderNodeAtHeight(group, group.Nodes[start+i], barWidth, rowHeight)
					}
				}
				row := lipgloss.JoinHorizontal(lipgloss.Top, bars...)
				rowLines := strings.Split(row, "\n")
				if targets != nil {
					line := len(lines) + 1 + len(bodyLines)
					for i := start; i < min(start+columns, len(group.Nodes)); i++ {
						*targets = append(*targets, pageTarget{
							focus: FocusID{Group: group.Name, Node: group.Nodes[i].Name},
							start: line, end: line + len(rowLines), column: i - start,
						})
					}
				}
				// Borders alone do not make a card's content visible.
				contentStart := len(lines) + 1 + len(bodyLines) + 1
				contentEnd := contentStart + len(rowLines) - 2
				if visible != nil && contentStart < viewportEnd && contentEnd > m.scrollY {
					for i := start; i < min(start+columns, len(group.Nodes)); i++ {
						*visible = append(*visible, group.Nodes[i].Name)
					}
				}
				if rowHasFocus {
					nodeFocusBodyStart = len(bodyLines)
					nodeFocusBodyEnd = len(bodyLines) + len(rowLines)
				}
				bodyLines = append(bodyLines, rowLines...)
			}
		}

		title := ui.FormatProxyGroupTitle(group.Name, group.Type, len(group.Nodes))
		section := ui.RenderBorderedSection(m.theme, title, strings.Join(bodyLines, "\n"), inner)
		sectionLines := strings.Split(section, "\n")
		sectionBase := len(lines)
		lines = append(lines, sectionLines...)

		// Map body-relative focus into absolute line indices (body starts after top border).
		// Group focus spans top border + header body line so the section title stays
		// visible when scrolling to the first group (scrollY can pin to 0).
		bodyOffset := sectionBase + 1
		if groupFocused {
			focusStart = sectionBase
			focusEnd = bodyOffset + groupBodyLine + 1
			if focusWholeGroup {
				focusEnd = len(lines)
			}
		}
		if nodeFocusBodyStart >= 0 {
			focusStart = bodyOffset + nodeFocusBodyStart
			focusEnd = bodyOffset + nodeFocusBodyEnd
		}
	}
	return lines, focusStart, focusEnd
}

// ensureFocusVisible scrolls so the focused group/node stays inside the viewport.
func (m *Model) ensureFocusVisible() {
	if m.height <= 0 || len(m.groups) == 0 {
		return
	}
	lines, focusStart, focusEnd := m.buildContent(false)
	m.scrollY = ui.EnsureLineVisible(m.scrollY, max(1, m.height-len(m.routingHeader())), len(lines), focusStart, focusEnd)
}

// renderNode renders a fixed-width proxy card with enough height for its full name.
func (m *Model) renderNode(group protocol.ProxyGroup, node protocol.ProxyNode, width int) string {
	return m.renderNodeAtHeight(group, node, width, 0)
}

// renderNodeAtHeight pads above metadata to align cards with the tallest in their row.
func (m *Model) renderNodeAtHeight(group protocol.ProxyGroup, node protocol.ProxyNode, width, height int) string {
	id := FocusID{Group: group.Name, Node: node.Name}
	focus := "  "
	if m.focus == id && (!m.routing.available || m.routing.focus < 0) {
		focus = ui.FocusMarker
	}
	selected := " "
	if group.Now == node.Name {
		selected = m.theme.Info.Render("●")
	}
	if m.pending[id] {
		selected = "…"
	}
	metadata := strings.ToUpper(node.Type)
	if metadata == "" {
		metadata = ui.MissingValue
	}
	if node.XUDP {
		metadata += " / XUDP"
	} else if node.UDP {
		metadata += " / UDP"
	}
	// Network/protocol metadata shares the TCP/UDP network styling.
	metadata = ui.StyleNetwork(m.theme, metadata)
	delayName := node.Name
	if m.groupIndex(delayName) >= 0 {
		delayName = m.selectedLeaf(delayName)
	}
	delay := DelayState{}
	if delayName != "" {
		delay = m.delays[delayName]
	}
	metadata = ansi.Wrap(metadata+"  "+renderDelay(m.theme, delay, m.now), max(1, width-4), "")
	// Reserve borders (2), padding (2), and focus/selection markers (4).
	// Wrap before adding markers so continuation lines align with the name.
	name := ansi.Wrap(ui.DisplayProxyName(node.Name), max(1, width-8), "")
	name += strings.Repeat("\n", max(0, height-2-lipgloss.Height(name)-lipgloss.Height(metadata)))
	name = strings.ReplaceAll(name, "\n", "\n    ")
	content := fmt.Sprintf("%s%s %s\n%s", focus, selected, name, metadata)
	style := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1).Width(width)
	// Accent the focused node only while content owns keyboard focus.
	if m.focus == id && m.contentFocused && (!m.routing.available || m.routing.focus < 0) {
		style = style.BorderForeground(m.theme.ColorAccent)
	}
	return style.Render(content)
}

func (m *Model) columns() int {
	return m.columnsFor(ui.SectionTextWidth(ui.FullSectionInner(m.width)))
}

// columnsFor picks a node-card column count for a given section text width.
// Cards are ~25 wide (design P1): textW/25 gives 3 columns at 100 terminal
// columns and 2 at 72; below 25 it degrades to a single column automatically.
func (m *Model) columnsFor(textW int) int {
	return max(1, textW/25)
}

func (m *Model) selectFocused() tea.Cmd {
	if m.sharedRefresh != nil && !m.groupsFresh {
		m.lastError = "Candidates unavailable; wait for a successful refresh"
		return nil
	}

	if m.client == nil || m.focus.Node == "" {
		return nil
	}
	var revision *uint64
	if m.routing.available && m.focus.Group == "GLOBAL" {
		for id, pending := range m.pending {
			if id.Group == "GLOBAL" && pending {
				return nil
			}
		}
		if !m.globalCandidatesCurrent() {
			m.lastError = "GLOBAL candidates changed; wait for refresh"
			return nil
		}
		value := *m.groupsRevision
		revision = &value
	}
	m.lastError = ""
	id := m.focus
	m.pending[id] = true
	operationID := m.newOperationID()
	routing, epoch, subscription := revision != nil, m.routing.epoch, m.groupsSubscription
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		outcome, err := m.client.SelectProxy(ctx, id.Group, protocol.ProxySelectionRequest{OperationID: operationID, Name: id.Node, IfRevision: revision})
		result := selectionResultMsg{warnings: outcome.WarningOutcome, group: id.Group, node: id.Node, err: err, routing: routing, epoch: epoch, subscription: subscription}
		if routing || m.sharedRefresh != nil {
			return ui.PageResultMsg{Page: ui.PageProxies, Result: result}
		}
		return result
	}
}

func (m *Model) groupNameSet() map[string]struct{} {
	names := make(map[string]struct{}, len(m.groups))
	for _, group := range m.groups {
		names[group.Name] = struct{}{}
	}
	return names
}

func (m *Model) delayTestLeaves() []string {
	skip := m.groupNameSet()
	seen := make(map[string]struct{})
	var leaves []string
	for _, group := range m.groups {
		for _, node := range group.Nodes {
			if _, isGroup := skip[node.Name]; isGroup {
				continue
			}
			if _, dup := seen[node.Name]; dup {
				continue
			}
			seen[node.Name] = struct{}{}
			leaves = append(leaves, node.Name)
		}
	}
	return leaves
}

func (m *Model) startDelay(name string) tea.Cmd {
	m.delayTestGen++
	gen := m.delayTestGen
	if m.inFlight == nil {
		m.inFlight = make(map[string]uint64)
	}
	m.inFlight[name] = gen
	ctx, cancel := context.WithCancel(context.Background())
	if m.contextFactory != nil {
		cancel()
		ctx, cancel = m.contextFactory()
	}
	task := &delayTask{cancel: cancel, automatic: m.autoQueued[name], previous: m.delays[name]}
	m.delayTasks[name] = task
	delete(m.autoQueued, name)
	if m.autoEnabled {
		m.autoSeen[name] = true
	}
	m.delays[name] = DelayState{Kind: DelayTesting}
	client := m.client
	return func() tea.Msg {
		defer cancel()
		ctx, timeoutCancel := context.WithTimeout(ctx, 10*time.Second)
		defer timeoutCancel()
		if err := ctx.Err(); err != nil {
			return proxyResult(delayResultMsg{node: name, err: err, gen: gen, cancelled: diagnostics.NormalCancellation(ctx, err)})
		}
		result, err := client.DelayProxy(ctx, name, protocol.DelayTestRequest{})
		delay := uint16(0)
		if err == nil {
			delay = result.Delays[name]
		}
		return proxyResult(delayResultMsg{node: name, delay: delay, err: err, gen: gen, cancelled: diagnostics.NormalCancellation(ctx, err)})
	}
}

func (m *Model) fillSlots() []tea.Cmd {
	var cmds []tea.Cmd
	for len(m.inFlight) < m.preferences.LatencyTestConcurrency {
		name, ok := m.popNextQueuedName()
		if !ok {
			break
		}
		cmds = append(cmds, m.startDelay(name))
	}
	return cmds
}

func (m *Model) delayCmds() tea.Cmd {
	cmds := m.fillSlots()
	if spin := m.delaySpinCmdIfNeeded(); spin != nil {
		cmds = append(cmds, spin)
	}
	return tea.Batch(cmds...)
}

func (m *Model) popNextQueuedName() (string, bool) {
	for i, name := range m.queue {
		if _, flying := m.inFlight[name]; flying {
			continue
		}
		m.queue = append(m.queue[:i], m.queue[i+1:]...)
		return name, true
	}
	return "", false
}

func (m *Model) enqueueFront(name string) {
	next := make([]string, 0, len(m.queue)+1)
	next = append(next, name)
	for _, existing := range m.queue {
		if existing != name {
			next = append(next, existing)
		}
	}
	m.queue = next
}

func (m *Model) testAll() tea.Cmd {
	if m.sharedRefresh != nil && !m.groupsFresh {
		m.lastError = "Candidates unavailable; wait for a successful refresh"
		return nil
	}

	m.autoQueued = make(map[string]bool)
	for _, task := range m.delayTasks {
		task.automatic = false
	}
	m.queue = m.delayTestLeaves()
	return m.delayCmds()
}

func (m *Model) testNode(node string) tea.Cmd {
	if m.sharedRefresh != nil && !m.groupsFresh {
		m.lastError = "Candidates unavailable; wait for a successful refresh"
		return nil
	}

	if node == "" {
		return nil
	}
	if _, isGroup := m.groupNameSet()[node]; isGroup {
		return nil
	}
	if _, flying := m.inFlight[node]; flying {
		if task := m.delayTasks[node]; task != nil {
			task.automatic = false
		}
		return nil
	}
	delete(m.autoQueued, node)
	m.enqueueFront(node)
	return m.delayCmds()
}

func (m *Model) testFocused() tea.Cmd {
	return m.testNode(m.focus.Node)
}

func (m *Model) hasTesting() bool {
	for _, delay := range m.delays {
		if delay.Kind == DelayTesting {
			return true
		}
	}
	return false
}

// delaySpinCmdIfNeeded starts a generation-owned spin loop while any delay test is in flight.
func (m *Model) delaySpinCmdIfNeeded() tea.Cmd {
	if !m.hasTesting() {
		m.delaySpinning = false
		return nil
	}
	m.delaySpinGen++
	gen := m.delaySpinGen
	m.delaySpinning = true
	return func() tea.Msg { return proxyResult(startDelaySpinMsg{gen: gen}) }
}

func classifyDelayError(err error) DelayKind {
	var api protocol.APIError
	if errors.As(err, &api) && api.Code == protocol.CodeInvalidArgument {
		return DelayInvalid
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return DelayTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return DelayTimeout
	}
	return DelayFailed
}

// delayStyle maps latency state onto the theme color ladder.
// Bands (ms): <100 good, 100–399 mid, ≥400 bad; timeout/failed/invalid → DelayBad; untested → Muted; testing → Warning.
func delayStyle(theme ui.Theme, delay DelayState) lipgloss.Style {
	switch delay.Kind {
	case DelayTesting:
		return theme.Warning
	case DelayTimeout, DelayFailed, DelayInvalid:
		return theme.DelayBad
	case DelayValue:
		switch {
		case delay.Milliseconds < 100:
			return theme.DelayGood
		case delay.Milliseconds < 400:
			return theme.DelayMid
		default:
			return theme.DelayBad
		}
	default:
		return theme.Muted
	}
}

func renderDelay(theme ui.Theme, delay DelayState, now time.Time) string {
	style := delayStyle(theme, delay)
	switch delay.Kind {
	case DelayTesting:
		if now.IsZero() {
			now = time.Unix(0, 0)
		}
		return style.Render(ui.SpinnerFrame(now, delaySpinInterval))
	case DelayValue:
		return style.Render(fmt.Sprintf("%d ms", delay.Milliseconds))
	case DelayTimeout:
		return style.Render(ui.TimeoutLabel)
	case DelayFailed:
		return style.Render(ui.FailedLabel)
	case DelayInvalid:
		return style.Render(ui.ProxyDelayInvalid)
	default:
		return style.Render(ui.MissingValue)
	}
}

var fallbackOperationID atomic.Uint64

func defaultOperationID() string {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err == nil {
		return "tui-" + hex.EncodeToString(raw)
	}
	return fmt.Sprintf("tui-%d", fallbackOperationID.Add(1))
}

// SetSnapshotState receives the shared observer's resource presentation state.
func (m *Model) SetSnapshotState(resource string, state ui.SnapshotState) {
	if m.snapshotStates == nil {
		m.snapshotStates = make(map[string]ui.SnapshotState)
	}
	m.snapshotStates[resource] = state
}

// SetSnapshotRefresh attaches shared-observation mode; the root schedules proxy reads.
func (m *Model) SetSnapshotRefresh(refresh func(bool) tea.Cmd) { m.sharedRefresh = refresh }

func (m *Model) snapshotPlaceholder(resource, empty string) string {
	if state, ok := m.snapshotStates[resource]; ok {
		return m.Placeholder(m.theme, state, empty)
	}
	return empty
}

// InvalidatesSnapshots retires queries started before a selection finished.
func (selectionResultMsg) InvalidatesSnapshots() bool { return true }
