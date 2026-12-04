package webgui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/diagnostics"
	"github.com/mihari-proxy/mihari/internal/logging"
	"github.com/mihari-proxy/mihari/internal/platform"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

// Client is the typed control surface used by the Web GUI page.
type Client interface {
	WebGUI(context.Context) (protocol.WebGUIStatus, error)
	InstallPanel(context.Context, string, protocol.PanelInstallRequest) (protocol.MutationResult, error)
	UpdatePanel(context.Context, string, protocol.MutationRequest) (protocol.MutationResult, error)
	ActivatePanel(context.Context, string, protocol.MutationRequest) (protocol.MutationResult, error)
	RollbackPanel(context.Context, string, protocol.MutationRequest) (protocol.MutationResult, error)
	UninstallPanel(context.Context, string, protocol.MutationRequest) (protocol.MutationResult, error)
	ReinstallPanel(context.Context, string, protocol.MutationRequest) (protocol.MutationResult, error)
	OpenWebGUI(context.Context, string) (protocol.WebGUIOpenResult, error)
}

type statusResultMsg struct {
	status        protocol.WebGUIStatus
	err           error
	checkVersions bool
}

type mutationDoneMsg struct {
	changedPanel string
	pendingKey   string
	warnings     protocol.WarningOutcome
	operation    logging.OperationMetadata
	err          error
}

// Err implements the shell's action-outcome contract so panel lifecycle
// mutations are classified Succeeded/Failed in the Recent operations ledger.
func (m mutationDoneMsg) Err() error { return m.err }

var _ interface{ Err() error } = mutationDoneMsg{}

// Model is the Web GUI lifecycle page.
type Model struct {
	ui.SnapshotClock
	snapshotStates             map[string]ui.SnapshotState
	sharedRefresh              func(bool) tea.Cmd
	checkVersionsAfterSnapshot bool
	versions                   map[string]panelVersionState
	ctx                        context.Context
	client                     Client
	openBrowser                func(string) error
	newOperationID             func() string
	available                  bool
	status                     protocol.WebGUIStatus
	selected                   int
	action                     int
	menuOpen                   bool
	menuIndex                  int
	lastError                  string
	toast                      string
	contentFocused             bool
	width                      int
	height                     int
	theme                      ui.Theme
	installing                 map[string]bool
	installClock               time.Time
	installSpinGen             uint64
	versionClock               time.Time
	versionSpinGen             uint64
	versionSpinning            bool
}

// New constructs a Web GUI page with background context.
func New(client Client, capabilities []string) *Model {
	return NewWithContext(context.Background(), client, capabilities)
}

// NewWithContext constructs a Web GUI page bound to ctx.
func NewWithContext(ctx context.Context, client Client, capabilities []string) *Model {
	if ctx == nil {
		ctx = context.Background()
	}
	return &Model{
		ctx: ctx, client: client, available: slices.Contains(capabilities, protocol.CapabilityWebGUI),
		openBrowser: platform.OpenBrowser, newOperationID: randomOperationID, theme: ui.DefaultTheme(),
	}
}

// SetOpenBrowser injects the browser launcher (tests and headless environments).
func (m *Model) SetOpenBrowser(open func(string) error) {
	if open != nil {
		m.openBrowser = open
	}
}

// SetOperationID injects deterministic operation IDs for tests.
func (m *Model) SetOperationID(gen func() string) {
	if gen != nil {
		m.newOperationID = gen
	}
}

func (m *Model) ID() ui.PageID { return ui.PageWebGUI }

func (m *Model) SetSize(width, height int) { m.width, m.height = width, height }

// SetContentFocused reports whether the root shell has given keyboard focus to this page.
func (m *Model) SetContentFocused(focused bool) { m.contentFocused = focused }

func (m *Model) FocusFirst() {
	m.action, m.menuIndex = 0, 0
	m.menuOpen = false
	if len(m.status.Panels) > 0 {
		m.selected = 0
	}
}

func (m *Model) SetCapabilities(capabilities []string) {
	m.available = slices.Contains(capabilities, protocol.CapabilityWebGUI)
	if !m.available {
		m.menuOpen = false
	}
}

func (m *Model) SetStatus(status protocol.WebGUIStatus) {
	previous, hadSelection := m.selectedPanel()
	status.Panels = append([]protocol.PanelStatus(nil), status.Panels...)
	m.status = status
	if hadSelection {
		index := slices.IndexFunc(status.Panels, func(panel protocol.PanelStatus) bool { return panel.ID == previous.ID })
		if index >= 0 {
			m.selected = index
		} else {
			m.menuOpen = false
			m.action = 0
		}
	}
	if m.selected >= len(m.status.Panels) {
		m.selected = max(0, len(m.status.Panels)-1)
	}
	if panel, ok := m.selectedPanel(); !ok || panel.InstalledBuild == "" {
		m.action = 0
		m.menuOpen = false
	}
}

// FooterHints returns contextual shortcuts for the root shell footer.
func (m *Model) FooterHints() string {
	return ui.RenderFooter(m.ID(), m.HelpMode(), ui.FooterOpt{WebGUIAvailable: m.available})
}

func (m *Model) Load() tea.Cmd {
	return m.load(true)
}

func (m *Model) load(checkVersions bool) tea.Cmd {
	if m.sharedRefresh != nil {
		m.checkVersionsAfterSnapshot = m.checkVersionsAfterSnapshot || checkVersions
		return m.sharedRefresh(false)
	}
	if !m.available || m.client == nil {
		return nil
	}
	return func() tea.Msg {
		status, err := m.client.WebGUI(m.ctx)
		return ui.PageResultMsg{Page: ui.PageWebGUI, Result: statusResultMsg{status: status, err: err, checkVersions: checkVersions}}
	}
}

func (m *Model) Update(message tea.Msg) (ui.Page, tea.Cmd) {
	switch typed := message.(type) {
	case panelVersionMsg:
		state, ok := m.versions[typed.id]
		if !ok || typed.generation != state.generation {
			return m, nil
		}
		state.latest, state.checking, state.failed = typed.result.Latest, false, typed.err != nil || typed.result.Latest == ""
		if !state.failed {
			state.checkedAt = time.Now()
		}
		m.versions[typed.id] = state
		return m, nil
	case versionSpinTickMsg:
		if typed.gen != m.versionSpinGen || !m.anyVersionChecking() {
			if typed.gen == m.versionSpinGen {
				m.versionSpinning = false
			}
			return m, nil
		}
		m.versionClock = typed.at
		return m, m.versionTick()
	case ui.ActionPendingMsg:
		return m, m.beginInstall(typed)
	case installSpinTickMsg:
		if typed.gen != m.installSpinGen || len(m.installing) == 0 {
			return m, nil
		}
		m.installClock = typed.at
		return m, m.installTick()
	case statusResultMsg:
		if typed.err != nil {
			m.lastError = ui.WebGUIUnavailable
		} else {
			m.lastError = ""
			m.SetStatus(typed.status)
			if typed.checkVersions {
				return m, m.checkPanelVersions()
			}
		}
		return m, nil
	case mutationDoneMsg:
		delete(m.installing, typed.pendingKey)
		if typed.err != nil {
			m.toast = diagnostics.EscapeTerminal(typed.err.Error())
		} else {
			m.toast = ""
			if typed.changedPanel != "" {
				if m.versions != nil {
					m.versions[typed.changedPanel] = panelVersionState{generation: m.versions[typed.changedPanel].generation + 1}
				}
				return m, tea.Batch(m.load(false), m.checkPanelVersion(typed.changedPanel), m.ensureVersionSpin())
			}
		}
		return m, m.load(false)
	case tea.KeyPressMsg:
		if !m.available {
			if typed.String() == "esc" {
				return m, func() tea.Msg { return ui.FocusRailMsg{} }
			}
			return m, nil
		}
		return m, m.handleKey(typed.String())
	}
	return m, nil
}

func (m *Model) handleKey(name string) tea.Cmd {
	if m.menuOpen {
		return m.handleMenuKey(name)
	}
	switch name {
	case "esc":
		return func() tea.Msg { return ui.FocusRailMsg{} }
	case "up", "k":
		if m.selected > 0 {
			m.selected--
			m.action = 0
		}
	case "down", "j":
		if m.selected+1 < len(m.status.Panels) {
			m.selected++
			m.action = 0
		}
	case "tab", "right":
		m.moveAction(1)
	case "shift+tab", "left":
		m.moveAction(-1)
	case "enter":
		panel, ok := m.selectedPanel()
		if !ok {
			return nil
		}
		if panel.InstalledBuild == "" {
			return m.installSelected()
		}
		if m.action == 0 {
			return m.openBrowserAction()
		}
		m.menuOpen, m.menuIndex = true, 0
	case "space":
		if panel, ok := m.selectedPanel(); !ok || panel.InstalledBuild == "" {
			return nil
		}
		return m.activateSelected()
	case "o":
		if panel, ok := m.selectedPanel(); !ok || panel.InstalledBuild == "" {
			return nil
		}
		return m.openBrowserAction()
	case "i":
		return m.installSelected()
	case "u":
		return m.updateSelected()
	case "r":
		return m.reinstallSelected()
	case "x", "d":
		return m.uninstallSelected()
	case "b":
		return m.rollbackSelected()
	}
	return nil
}

func (m *Model) selectedPanel() (protocol.PanelStatus, bool) {
	if m.selected < 0 || m.selected >= len(m.status.Panels) {
		return protocol.PanelStatus{}, false
	}
	return m.status.Panels[m.selected], true
}

func (m *Model) activateSelected() tea.Cmd {
	panel, ok := m.selectedPanel()
	if !ok || m.client == nil {
		return nil
	}
	operationID := m.newOperationID()
	operation := logging.OperationMetadata{ID: operationID, Name: "panel.activate"}
	ctx := logging.WithOperation(m.ctx, operation)
	return func() tea.Msg {
		return ui.ActionIntentMsg{
			Action: ui.ActionActivatePanel, Page: ui.PageWebGUI, Capability: protocol.CapabilityWebGUI,
			Key: "panel:activate:" + panel.ID, Title: ui.ActivatePanelTitle, Object: panel.Name,
			Impact: ui.ActivatePanelImpact, Rollback: ui.ActivatePanelRollback,
			Execute: func() tea.Msg {
				result, err := m.client.ActivatePanel(ctx, panel.ID, protocol.MutationRequest{OperationID: operationID})
				return mutationDoneMsg{operation: operation, err: err, warnings: result.WarningOutcome}
			},
		}
	}
}

func (m *Model) installSelected() tea.Cmd {
	panel, ok := m.selectedPanel()
	if !ok || m.client == nil {
		return nil
	}
	operationID := m.newOperationID()
	operation := logging.OperationMetadata{ID: operationID, Name: "panel.install"}
	ctx := logging.WithOperation(m.ctx, operation)
	return func() tea.Msg {
		return ui.ActionIntentMsg{
			Action: ui.ActionInstallPanel, Page: ui.PageWebGUI, Capability: protocol.CapabilityWebGUI,
			Key: "panel:install:" + panel.ID, Title: ui.InstallPanelTitle, Object: panel.Name,
			Impact: ui.InstallPanelImpact, Rollback: ui.InstallPanelRollback,
			Execute: func() tea.Msg {
				result, err := m.client.InstallPanel(ctx, panel.ID, protocol.PanelInstallRequest{OperationID: operationID})
				return mutationDoneMsg{changedPanel: panel.ID, pendingKey: "panel:install:" + panel.ID, operation: operation, err: err, warnings: result.WarningOutcome}
			},
		}
	}
}

// updateSelected builds an update intent whose result clears the panel's progress.
func (m *Model) updateSelected() tea.Cmd {
	panel, ok := m.selectedPanel()
	if !ok || m.client == nil {
		return nil
	}
	operationID := m.newOperationID()
	operation := logging.OperationMetadata{ID: operationID, Name: "panel.update"}
	ctx := logging.WithOperation(m.ctx, operation)
	return func() tea.Msg {
		return ui.ActionIntentMsg{
			Action: ui.ActionUpdatePanel, Page: ui.PageWebGUI, Capability: protocol.CapabilityWebGUI,
			Key: "panel:update:" + panel.ID, Title: ui.UpdatePanelTitle, Object: panel.Name,
			Impact: ui.UpdatePanelImpact, Rollback: ui.UpdatePanelRollback,
			Execute: func() tea.Msg {
				result, err := m.client.UpdatePanel(ctx, panel.ID, protocol.MutationRequest{OperationID: operationID})
				return mutationDoneMsg{changedPanel: panel.ID, pendingKey: "panel:update:" + panel.ID, operation: operation, err: err, warnings: result.WarningOutcome}
			},
		}
	}
}

func (m *Model) rollbackSelected() tea.Cmd {
	panel, ok := m.selectedPanel()
	if !ok || m.client == nil || panel.RollbackBuild == "" {
		return nil
	}
	operationID := m.newOperationID()
	operation := logging.OperationMetadata{ID: operationID, Name: "panel.rollback"}
	ctx := logging.WithOperation(m.ctx, operation)
	return func() tea.Msg {
		return ui.ActionIntentMsg{
			Action: ui.ActionRollbackPanel, Page: ui.PageWebGUI, Capability: protocol.CapabilityWebGUI,
			Key: "panel:rollback:" + panel.ID, Title: ui.RollbackPanelTitle, Object: panel.Name,
			Impact: ui.RollbackPanelImpact, Rollback: ui.RollbackPanelRollback,
			Execute: func() tea.Msg {
				result, err := m.client.RollbackPanel(ctx, panel.ID, protocol.MutationRequest{OperationID: operationID})
				return mutationDoneMsg{changedPanel: panel.ID, operation: operation, err: err, warnings: result.WarningOutcome}
			},
		}
	}
}

func (m *Model) uninstallSelected() tea.Cmd {
	panel, ok := m.selectedPanel()
	if !ok || m.client == nil {
		return nil
	}
	// Only uninstall when something is installed (or marked active).
	// InstalledBuild empty = not installed, same source of truth as the
	// rendered "Installed —" line (design W2).
	if panel.InstalledBuild == "" && !panel.Active {
		return nil
	}
	operationID := m.newOperationID()
	operation := logging.OperationMetadata{ID: operationID, Name: "panel.uninstall"}
	ctx := logging.WithOperation(m.ctx, operation)
	return func() tea.Msg {
		return ui.ActionIntentMsg{
			Action: ui.ActionUninstallPanel, Page: ui.PageWebGUI, Capability: protocol.CapabilityWebGUI,
			Key: "panel:uninstall:" + panel.ID, Title: ui.UninstallPanelTitle, Object: panel.Name,
			Impact: ui.UninstallPanelImpact, Rollback: ui.UninstallPanelRollback,
			Execute: func() tea.Msg {
				result, err := m.client.UninstallPanel(ctx, panel.ID, protocol.MutationRequest{OperationID: operationID})
				return mutationDoneMsg{changedPanel: panel.ID, operation: operation, err: err, warnings: result.WarningOutcome}
			},
		}
	}
}

func (m *Model) reinstallSelected() tea.Cmd {
	panel, ok := m.selectedPanel()
	if !ok || m.client == nil {
		return nil
	}
	operationID := m.newOperationID()
	operation := logging.OperationMetadata{ID: operationID, Name: "panel.reinstall"}
	ctx := logging.WithOperation(m.ctx, operation)
	return func() tea.Msg {
		return ui.ActionIntentMsg{
			Action: ui.ActionReinstallPanel, Page: ui.PageWebGUI, Capability: protocol.CapabilityWebGUI,
			Key: "panel:reinstall:" + panel.ID, Title: ui.ReinstallPanelTitle, Object: panel.Name,
			Impact: ui.ReinstallPanelImpact, Rollback: ui.ReinstallPanelRollback,
			Execute: func() tea.Msg {
				result, err := m.client.ReinstallPanel(ctx, panel.ID, protocol.MutationRequest{OperationID: operationID})
				return mutationDoneMsg{changedPanel: panel.ID, pendingKey: "panel:reinstall:" + panel.ID, operation: operation, err: err, warnings: result.WarningOutcome}
			},
		}
	}
}

func (m *Model) openBrowserAction() tea.Cmd {
	if m.client == nil {
		return nil
	}
	panel, ok := m.selectedPanel()
	if !ok {
		return nil
	}
	openBrowser := m.openBrowser
	if openBrowser == nil {
		openBrowser = platform.OpenBrowser
	}
	object := panel.Name
	if object == "" {
		object = panel.ID
	}
	return func() tea.Msg {
		return ui.ActionIntentMsg{
			Action: ui.ActionOpenWebGUI, Page: ui.PageWebGUI, Capability: protocol.CapabilityWebGUI,
			Key: "web-gui:open:" + panel.ID, Title: ui.OpenWebGUITitle, Object: object,
			Impact: ui.OpenWebGUIImpact, Rollback: ui.OpenWebGUIRollback,
			Execute: func() tea.Msg {
				// Token stays inside this command; never surface it in the view.
				// Open the focused panel at /__mihari/panels/{id}/ so panels can run concurrently.
				result, err := m.client.OpenWebGUI(m.ctx, panel.ID)
				if err != nil {
					return mutationDoneMsg{err: err}
				}
				if err := openBrowser(result.OpenURL); err != nil {
					return mutationDoneMsg{err: err}
				}
				return mutationDoneMsg{}
			},
		}
	}
}

func (m *Model) layoutWidth() int {
	if m.width > 0 {
		return m.width
	}
	return 100
}

func boolState(label string, enabled bool) string {
	state := ui.OffLabel
	if enabled {
		state = ui.OnLabel
	}
	return label + " " + state
}

func valueOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func randomOperationID() string {
	var value [8]byte
	_, _ = rand.Read(value[:])
	return hex.EncodeToString(value[:])
}

// SetSnapshotState receives the shared observer's resource presentation state.
func (m *Model) SetSnapshotState(resource string, state ui.SnapshotState) {
	if m.snapshotStates == nil {
		m.snapshotStates = make(map[string]ui.SnapshotState)
	}
	m.snapshotStates[resource] = state
}

// SetSnapshotRefresh uses the root's shared resource owner for ordinary reads.
func (m *Model) SetSnapshotRefresh(refresh func(bool) tea.Cmd) { m.sharedRefresh = refresh }

// ObserveStatus applies a shared snapshot and resumes an entry's version check.
func (m *Model) ObserveStatus(status protocol.WebGUIStatus) tea.Cmd {
	m.SetStatus(status)
	return m.ConfirmSnapshot()
}

func (m *Model) snapshotPlaceholder(resource, empty string) string {
	if state, ok := m.snapshotStates[resource]; ok {
		return m.Placeholder(m.theme, state, empty)
	}
	return empty
}

// ConfirmSnapshot resumes entry checks even when shared data did not change.
func (m *Model) ConfirmSnapshot() tea.Cmd {
	if m.checkVersionsAfterSnapshot {
		m.checkVersionsAfterSnapshot = false
		return m.checkPanelVersions()
	}
	return nil
}
