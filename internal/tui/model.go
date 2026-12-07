package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	lipgloss "charm.land/lipgloss/v2"
	"github.com/mihari-proxy/mihari/internal/app"
	"github.com/mihari-proxy/mihari/internal/buildinfo"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/diagnostics"
	"github.com/mihari-proxy/mihari/internal/logging"
	"github.com/mihari-proxy/mihari/internal/service"
	"github.com/mihari-proxy/mihari/internal/state"
	connectionspage "github.com/mihari-proxy/mihari/internal/tui/pages/connections"
	logspage "github.com/mihari-proxy/mihari/internal/tui/pages/logs"
	"github.com/mihari-proxy/mihari/internal/tui/pages/overview"
	proxypage "github.com/mihari-proxy/mihari/internal/tui/pages/proxies"
	rulespage "github.com/mihari-proxy/mihari/internal/tui/pages/rules"
	setuppage "github.com/mihari-proxy/mihari/internal/tui/pages/setup"
	subscriptionspage "github.com/mihari-proxy/mihari/internal/tui/pages/subscriptions"
	systempage "github.com/mihari-proxy/mihari/internal/tui/pages/system"
	trafficpage "github.com/mihari-proxy/mihari/internal/tui/pages/traffic"
	webguipage "github.com/mihari-proxy/mihari/internal/tui/pages/webgui"
	"github.com/mihari-proxy/mihari/internal/tui/session"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
	"github.com/mihari-proxy/mihari/internal/update"
)

type Model struct {
	refreshSession       *session.Session
	snapshotStates       map[session.EventKind]ui.SnapshotState
	snapshotValues       map[session.EventKind]session.Event
	streamSeen           map[session.EventKind]bool
	suppressSharedSync   bool
	endpointRestartApply func(context.Context, protocol.OnboardingStatus) (app.EndpointRestartResult, error)
	endpointRestart      *endpointRestartUI

	diagnosticWindow       *diagnosticWindow
	localDiagnosticHistory *diagnostics.History
	pages                  map[ui.PageID]ui.Page
	rail                   []ui.PageID
	railIndex              int
	active                 ui.PageID
	focus                  ui.Focus
	inputMode              ui.InputMode
	modal                  *Modal
	pageSettings           *pageSettingsDialog
	preferencesClient      pagePreferencesClient
	preferences            protocol.TUIPreferences
	preferencesLoaded      bool
	preferencesGeneration  uint64
	quitting               bool
	proxyNamesChecked      bool
	proxyNamesPending      []string
	width                  int
	height                 int
	theme                  ui.Theme
	events                 <-chan session.Event
	connected              bool
	stale                  bool
	reconnecting           bool
	mutationsEnabled       bool
	status                 protocol.Status
	statusEpoch            uint64
	statusEpochKnown       bool
	traffic                protocol.TrafficSample
	memory                 protocol.MemorySample
	connections            protocol.ConnectionList
	core                   protocol.CoreStatus
	subscriptions          protocol.SubscriptionList
	webGUI                 *protocol.WebGUIStatus
	monitor                MonitorModel
	operations             []ui.OperationRecord
	confirmationCmd        tea.Cmd
	confirmationCancel     tea.Cmd
	discardPrepared        func(update.PreparedUpdate) error
	setupObserved          bool
	setupReturn            ui.PageID
	pendingActions         map[string]ui.Action
	globalState            ui.GlobalState
	lastObservedAt         time.Time // last daemon stream sample; shown in stale footer
	relaunchRequested      bool
	relaunchWarning        string
	preparedUpdate         *update.PreparedUpdate
	installation           *installationUI
	preparedInstallation   *app.InstallationExecuteRequest
	preparedUninstall      bool
	deleteUnmatchedCommand bool
	now                    time.Time // spinner clock; advanced only while work is pending
	spinning               bool      // true while a spinner tick loop is scheduled
	spinGen                uint64    // generation so only the latest tick loop may reschedule
	// OS service observation for top-right status badge (local, not daemon IPC).
	serviceCtrl   systempage.ServiceController
	serviceStatus service.StatusKind
	serviceLoaded bool
	// Short reconnect reason shown after the stale footer label.
	daemonHint string
	// Daemon network features for Overview strip (via control client when live).
	pageCtx         context.Context
	networkClient   networkStatusClient
	systemProxy     protocol.SystemProxyStatus
	systemProxyOK   bool
	tunStatus       protocol.TunStatus
	tunOK           bool
	loggingHealth   LocalLoggingHealth
	loggingApply    loggingApplier
	loggingEpoch    uint64
	loggingRevision *uint64
	loggingLoaded   bool
	loggingStatus   protocol.LoggingStatus
	exportLogs      *ui.ExportLogsModel
}

// networkStatusClient is the minimal control surface for Overview network KPIs.
type networkStatusClient interface {
	SystemProxy(context.Context) (protocol.SystemProxyStatus, error)
	Tun(context.Context) (protocol.TunStatus, error)
}

// rootServiceStatusMsg is the root-level poll of OS service install state.
type rootServiceStatusMsg struct {
	generation uint64
	status     service.StatusKind
	err        error
}

// networkStatusMsg carries daemon-backed sysproxy/TUN snapshots for Overview and System.
type networkStatusMsg struct {
	egress      *protocol.EgressStatus
	egressPID   int
	egressEpoch uint64
	proxy       protocol.SystemProxyStatus
	proxyErr    error
	tun         protocol.TunStatus
	tunErr      error
}

type actionExecuteMsg struct{ Intent ui.ActionIntentMsg }

type actionCompletedMsg struct {
	Intent ui.ActionIntentMsg
	Result tea.Msg
}

// resultErr is the outcome contract every ActionIntentMsg Execute result must
// implement so the shell can classify actions for the Recent operations card.
type resultErr interface{ Err() error }

// spinnerTickMsg advances the braille spinner frame while pending work exists.
type spinnerTickMsg struct {
	t   time.Time
	gen uint64
}

// startSpinnerTickMsg kicks off the spinner tick loop without blocking callers
// (unlike tea.Tick). executeAction batches this with the action command.
type startSpinnerTickMsg struct{ gen uint64 }

const spinnerTickInterval = 100 * time.Millisecond

func spinnerTick(gen uint64) tea.Cmd {
	return tea.Tick(spinnerTickInterval, func(t time.Time) tea.Msg {
		return spinnerTickMsg{t: t, gen: gen}
	})
}

func NewModel() Model {
	return newModel(nil)
}

func newModel(proxyClient proxypage.Client) Model {
	return newModelWithPageClients(proxyClient, nil, nil, nil)
}

func newModelWithPageClients(proxyClient proxypage.Client, connectionsClient connectionspage.Client, rulesClient rulespage.Client, subscriptionsClient subscriptionspage.Client) Model {
	rail := ui.RailPages()
	pages := make(map[ui.PageID]ui.Page, len(rail))
	for _, id := range rail {
		pages[id] = ui.NewUnavailablePage(id)
	}
	pages[ui.PageOverview] = overview.New()
	pages[ui.PageTraffic] = trafficpage.New(nil, nil)
	pages[ui.PageProxies] = proxypage.New(proxyClient, nil)
	pages[ui.PageConnections] = connectionspage.New(connectionsClient, nil)
	pages[ui.PageRules] = rulespage.New(rulesClient, nil)
	pages[ui.PageLogs] = logspage.New(0)
	pages[ui.PageLogs].(*logspage.Model).SetPreferenceClient(connectionsClient, nil)
	pages[ui.PageSubscriptions] = subscriptionspage.New(subscriptionsClient, nil, nil)
	pages[ui.PageSetup] = setuppage.New(nil, nil)
	pages[ui.PageWebGUI] = webguipage.New(nil, nil)
	pages[ui.PageSystem] = systempage.New(nil, nil)
	active := rail[0]
	model := Model{
		preferencesClient: connectionsClient,
		diagnosticWindow:  newDiagnosticWindow(),
		pages:             pages, rail: rail, active: active,
		focus: ui.Focus{Area: ui.FocusRail, Page: active},
		width: 100, height: 28, theme: ui.DefaultTheme(), monitor: NewMonitor(),
		pendingActions: make(map[string]ui.Action),
		loggingEpoch:   1,
	}
	model.resizePages()
	return model
}

func NewModelWithEvents(events <-chan session.Event) Model {
	model := newModel(nil)
	model.events = events
	return model
}

// SetSelfUpdater configures the System page's local Mihari lifecycle action.
func (model *Model) SetSelfUpdater(updater systempage.SelfUpdater, currentVersion, binaryPath string, elevated func() bool) {
	if model == nil {
		return
	}
	if page, ok := model.pages[ui.PageSystem].(*systempage.Model); ok {
		page.SetSelfUpdater(updater, currentVersion, binaryPath, elevated)
	}
}

// SetSelfUpdateChannel supplies the selected platform's read-only discovery.
func (model *Model) SetSelfUpdateChannel(read func(context.Context) (string, error)) {
	if model == nil {
		return
	}
	if page, ok := model.pages[ui.PageSystem].(*systempage.Model); ok {
		page.SetSelfUpdateChannel(read)
	}
}

// RelaunchRequested reports whether the updated binary should enter the TUI.
func (model Model) RelaunchRequested() bool { return model.relaunchRequested }

// RelaunchWarning returns a partial-success summary for the restored terminal.
func (model Model) RelaunchWarning() string { return model.relaunchWarning }

type pageClient interface {
	proxypage.Client
	connectionspage.Client
	rulespage.Client
	subscriptionspage.Client
	setuppage.Client
	systempage.Client
	webguipage.Client
}

func newModelWithClientContext(ctx context.Context, events <-chan session.Event, client pageClient) Model {
	if ctx == nil {
		ctx = context.Background()
	}
	model := newModelWithPageClients(client, client, client, client)
	model.pages[ui.PageLogs].(*logspage.Model).SetPreferenceClient(client, func() (context.Context, context.CancelFunc) { return context.WithCancel(ctx) })
	model.pages[ui.PageSubscriptions].(*subscriptionspage.Model).SetContextFactory(func() (context.Context, context.CancelFunc) { return context.WithCancel(ctx) })
	if c, ok := client.(trafficpage.Client); ok {
		model.pages[ui.PageTraffic] = trafficpage.New(c, func() (context.Context, context.CancelFunc) { return context.WithCancel(ctx) })
	}
	model.pages[ui.PageSetup] = setuppage.NewWithContext(ctx, client, nil)
	model.pages[ui.PageSystem] = systempage.NewWithContext(ctx, client, nil, nil)
	model.pages[ui.PageWebGUI] = webguipage.NewWithContext(ctx, client, nil)
	model.resizePages()
	model.events = events
	model.pageCtx = ctx
	model.pages[ui.PageProxies].(*proxypage.Model).SetContextFactory(func() (context.Context, context.CancelFunc) { return context.WithCancel(ctx) })
	model.networkClient = client
	if source, ok := client.(diagnosticClient); ok {
		model.diagnosticWindow.client = source
	}
	return model
}

const servicePollInterval = 2 * time.Second

// servicePollTickMsg drives periodic OS service status refresh for the top-right badge.
type servicePollTickMsg struct{}

func (model Model) Init() tea.Cmd {
	var start tea.Cmd
	if model.needsSpinner() {
		gen := model.spinGen
		start = func() tea.Msg { return startSpinnerTickMsg{gen: gen} }
	}
	return tea.Batch(start, waitSessionEvent(model.events), model.loadRootServiceStatus(), model.scheduleServicePoll(), model.inspectInstallation(), model.scheduleDiagnosticPoll())
}

func (model Model) scheduleServicePoll() tea.Cmd {
	if model.serviceCtrl == nil {
		return nil
	}
	return tea.Tick(servicePollInterval, func(time.Time) tea.Msg {
		return servicePollTickMsg{}
	})
}

// SetServiceController injects the OS service controller used for the top-right badge
// and the System page. Safe to call before Run.
func (model *Model) SetServiceController(ctrl systempage.ServiceController) {
	if ctrl != nil {
		cached := &observedServiceController{ServiceController: ctrl}
		cached.generation.Store(1)
		cached.setPolicy(model.preferences.EffectivePerformance())
		ctrl = cached
	}
	model.serviceCtrl = ctrl
	if page, ok := model.pages[ui.PageSystem].(*systempage.Model); ok {
		page.SetServiceController(ctrl)
	}
}

// SetLoggingApplier injects the Run-owned local writer applier.
func (model *Model) SetLoggingApplier(applier loggingApplier) {
	if model == nil {
		return
	}
	model.loggingApply = applier
	if applier != nil {
		applier.Submit(logging.BootstrapConfig())
	}
}

// SetLocalLoggingHealth injects local TUI writer availability observed during bootstrap.
func (model *Model) SetLocalLoggingHealth(health LocalLoggingHealth) {
	if model == nil {
		return
	}
	model.loggingHealth = health
	model.syncSystemLoggingStatus(model.loggingStatus, model.loggingLoaded)
}

// SetLoggingHealth is retained for callers built against the PR 1 bootstrap API.
func (model *Model) SetLoggingHealth(health LocalLoggingHealth) {
	model.SetLocalLoggingHealth(health)
}

func (model Model) loadRootServiceStatus() tea.Cmd {
	ctrl := model.serviceCtrl
	if ctrl == nil {
		return nil
	}
	generation := uint64(0)
	if c, ok := ctrl.(interface{ ObservationGeneration() uint64 }); ok {
		generation = c.ObservationGeneration()
	}
	return func() tea.Msg {
		ctx := model.pageCtx
		if ctx == nil {
			ctx = context.Background()
		}
		status, err := readServiceStatus(ctx, ctrl)
		return rootServiceStatusMsg{status: status, err: err, generation: generation}
	}
}

func isOSServiceAction(action ui.Action) bool {
	switch action {
	case ui.ActionServiceInstall, ui.ActionServiceUninstall, ui.ActionServiceReinstall,
		ui.ActionServiceStart, ui.ActionServiceStop, ui.ActionServiceRestart:
		return true
	default:
		return false
	}
}

// syncSystemServiceStatus pushes the root-polled OS service state into the System page
// so the in-page Status line does not lag behind (or lead) the top-right badge.
func (model *Model) syncSystemServiceStatus() {
	page, ok := model.pages[ui.PageSystem].(*systempage.Model)
	if !ok {
		return
	}
	page.ApplyServiceStatus(model.serviceStatus, model.serviceLoaded)
}

// syncSystemNetworkStatus pushes the root-polled system-proxy/TUN snapshot into the
// System page so Network rows do not stay on Loading… until the page's own Load().
func (model *Model) syncSystemNetworkStatus() {
	page, ok := model.pages[ui.PageSystem].(*systempage.Model)
	if !ok {
		return
	}
	page.ApplyRootNetworkStatus(model.systemProxy, model.systemProxyOK, model.tunStatus, model.tunOK)
}

// Update routes shell, modal and page events while retaining ownership of asynchronous results.
func (model Model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	oldTraffic, _ := model.pages[model.active].(*trafficpage.Model)
	editingTraffic := oldTraffic != nil && oldTraffic.HelpMode() != ""
	next, command := model.update(message)
	updated := next.(Model)
	updated.updateSnapshotDemand(model)
	if page, ok := updated.pages[ui.PageTraffic].(*trafficpage.Model); ok {
		if cmd := page.SetActive(updated.active == ui.PageTraffic && !updated.quitting && !updated.reconnecting); cmd != nil {
			command = tea.Batch(command, cmd)
		}
		if editingTraffic && page.HelpMode() == "" && updated.inputMode == ui.InputText {
			updated.inputMode = ui.InputNavigation
		}
	}
	if page, ok := updated.pages[ui.PageProxies].(*proxypage.Model); ok {
		if updated.quitting {
			page.Stop()
			return updated, command
		}
		page.SetObscured(updated.pageSettings != nil || updated.modal != nil || page.HelpMode() != "" ||
			(updated.diagnosticWindow != nil && updated.diagnosticWindow.open) ||
			(updated.installation != nil && updated.installation.visible) ||
			(updated.exportLogs != nil && !updated.exportLogs.Closed()) || Classify(updated.width, updated.height) == ui.TooSmall)
		ready := updated.connected && !updated.reconnecting && updated.preferencesLoaded && updated.core.Status == "running"
		if updated.snapshotStates != nil {
			coreState := updated.snapshotStates[session.EventCore]
			ready = ready && coreState.Loaded && coreState.Failure == ""
		}
		auto := page.ReconcileAutoTests(updated.active == ui.PageProxies, ready, updated.statusEpoch, updated.core)
		if auto != nil {
			command = tea.Batch(command, auto)
		}
	}
	return updated, command
}

func (model Model) update(message tea.Msg) (tea.Model, tea.Cmd) {
	model.showDuplicateNames()
	if key, ok := message.(tea.KeyPressMsg); ok && key.String() == "ctrl+c" {
		if model.diagnosticWindow != nil {
			model.diagnosticWindow.close()
		}
		if page, ok := model.pages[ui.PageSubscriptions].(*subscriptionspage.Model); ok {
			page.Stop()
		}
		if page, ok := model.pages[ui.PageSetup].(*setuppage.Model); ok {
			page.Stop()
		}
		model.quitting = true
		return model, tea.Quit
	}
	if command, consumed := model.updateDiagnostics(message); consumed {
		return model, command
	}
	if key, ok := message.(tea.KeyPressMsg); ok {
		if command, consumed := model.retrySavedEndpoints(key); consumed {
			return model, command
		}
	}
	if model.endpointRestart != nil && model.endpointRestart.pending {
		if _, key := message.(tea.KeyPressMsg); key {
			return model, nil
		}
	}
	model.observeDiagnosticMessage(message)
	if command, consumed := model.updatePageSettings(message); consumed {
		return model, command
	}
	if command, consumed := model.updateInstallation(message); consumed {
		return model, command
	}
	if model.exportLogs != nil {
		if command, consumed := model.exportLogs.Update(message); consumed {
			return model, command
		}
		if !model.exportLogs.Closed() {
			if key, ok := message.(tea.KeyPressMsg); ok && (key.String() == "q" || key.String() == "ctrl+c") {
				return model, tea.Quit
			}
		}
	}
	switch typed := message.(type) {
	case ui.RefreshSnapshotsMsg:
		if model.refreshSession != nil {
			if typed.AfterMutation {
				model.refreshAfterOperation(typed.Page)
			} else {
				model.refreshSession.Refresh(pageSnapshots(typed.Page)...)
			}
			if typed.Page == ui.PageSystem {
				return model, model.loadRootServiceStatus()
			}
			return model, nil
		}
		return model, nil
	case subscriptionspage.Message:
		if result, ok := message.(interface{ InvalidatesSnapshots() bool }); ok && result.InvalidatesSnapshots() {
			model.refreshAfterOperation(ui.PageSubscriptions)
		}
		return model.dispatchPageTo(ui.PageSubscriptions, message)
	case ui.ErrorDetailMsg:
		model.modal = NewErrorDetail(typed.Title, typed.Body)
		return model, nil
	case errorCopyResultMsg:
		if typed.kind == ui.CopySentToTerminal {
			if model.modal == typed.modal {
				model.modal.copyStatus = ui.CopySentNotice
			}
			return model, typed.command
		}
		if model.modal == typed.modal {
			model.modal.copyStatus = "Copied"
			if typed.err != nil {
				model.modal.copyStatus = ui.CopyFailureText("Copy failed", typed.err)
			}
		}
		return model, nil
	case ui.RelaunchRequestMsg:
		if typed.Prepared != nil {
			page, ok := model.pages[ui.PageSystem].(*systempage.Model)
			if !ok || model.active != ui.PageSystem || !page.AcceptsMihariPreparation(typed.PreparationKey) {
				return model, func() tea.Msg { return ui.DiscardPreparedUpdateMsg{Prepared: *typed.Prepared} }
			}
		}
		model.relaunchRequested = true
		model.relaunchWarning = typed.Warning
		model.preparedUpdate = typed.Prepared
		return model, tea.Quit
	case ui.PageResultMsg:
		model.refreshAfterResult(typed.Page, typed.Result)
		if typed.Result == nil {
			return model, nil
		}
		if observed, ok := typed.Result.(ui.LoggingObservedMsg); ok {
			model.observeLogging(observed.Epoch, observed.Status)
		}
		return model.dispatchPageTo(typed.Page, typed.Result)
	case ui.LoggingObservedMsg:
		model.observeLogging(typed.Epoch, typed.Status)
		return model.dispatchPageTo(ui.PageSystem, typed)
	case servicePollTickMsg:
		return model, tea.Batch(model.loadRootServiceStatus(), model.scheduleServicePoll())
	case rootServiceStatusMsg:
		if c, ok := model.serviceCtrl.(interface{ ObservationGeneration() uint64 }); ok && typed.generation != 0 && typed.generation != c.ObservationGeneration() {
			return model, nil
		}
		model.serviceLoaded = true
		if typed.err != nil {
			// Status() normally maps not-installed to a nil error; keep a text fallback.
			if strings.Contains(strings.ToLower(typed.err.Error()), "not installed") {
				model.serviceStatus = service.StatusNotInstalled
			} else {
				model.serviceStatus = service.StatusUnknown
			}
		} else {
			model.serviceStatus = typed.status
		}
		model.refreshDaemonHintForService()
		model.syncOverview()
		// Keep System page status line in sync with the root badge source of truth.
		model.syncSystemServiceStatus()
		return model, nil
	case networkStatusMsg:
		if (typed.egressEpoch != 0 && typed.egressEpoch != model.statusEpoch) || (typed.egressPID != 0 && typed.egressPID != model.status.PID) {
			return model, nil
		}
		if typed.egress != nil && typed.egressPID == model.status.PID && typed.egressEpoch == model.statusEpoch {
			if page, ok := model.pages[ui.PageSystem].(*systempage.Model); ok {
				page.SetEgress(*typed.egress)
			}
		}
		if typed.proxyErr == nil {
			model.systemProxy = typed.proxy
			model.systemProxyOK = true
		} else {
			model.systemProxyOK = false
		}
		if typed.tunErr == nil {
			model.tunStatus = typed.tun
			model.tunOK = true
		} else {
			model.tunOK = false
		}
		model.syncOverview()
		// Keep System page Network rows aligned with the root poll (Overview already syncs).
		model.syncSystemNetworkStatus()
		return model, nil
	case sessionEventMsg:
		if !typed.Open {
			if page, ok := model.pages[ui.PageSubscriptions].(*subscriptionspage.Model); ok {
				page.ObserveConnection(false)
			}
			model.resetLogging(model.loggingEpoch)
			model.connected = false
			model.stale = true
			model.reconnecting = false
			model.mutationsEnabled = false
			model.globalState = ui.StateStale
			model.monitor.SetStale(true)
			model.setLogsStale(true)
			model.syncSystem()
			model.syncOverview()
			return model, model.loadRootServiceStatus()
		}
		// Refresh service install state when connectivity transitions, not on every stream tick.
		refreshService := typed.Event.Kind == session.EventConnected ||
			typed.Event.Kind == session.EventReconnecting ||
			typed.Event.Kind == session.EventTerminalError
		var command tea.Cmd
		if len(typed.Event.Batch) > 0 {
			model.suppressSharedSync = true
			var commands []tea.Cmd
			for _, event := range typed.Event.Batch {
				model.observeDiagnosticMessage(sessionEventMsg{Event: event, Open: true})
				commands = append(commands, model.applySessionEvent(event))
				refreshService = refreshService || event.Kind == session.EventConnected || event.Kind == session.EventReconnecting || event.Kind == session.EventTerminalError
			}
			model.suppressSharedSync = false
			model.syncSystem()
			model.syncOverview()
			if page, ok := model.pages[ui.PageSystem].(*systempage.Model); ok {
				commands = append(commands, page.SyncStartupNetwork())
			}
			commands = append(commands, model.syncSystemPorts(), model.spinnerCmdIfNeeded())
			command = tea.Batch(commands...)
		} else {
			command = model.applySessionEvent(typed.Event)
		}
		if refreshService {
			return model, tea.Batch(command, waitSessionEvent(model.events), model.loadRootServiceStatus())
		}
		return model, tea.Batch(command, waitSessionEvent(model.events))
	case ui.ApplySavedEndpointsMsg:
		return model, model.applySavedEndpoints(typed)
	case endpointRestartResultMsg:
		return model, model.finishEndpointRestart(typed)
	case setuppage.ReadyMsg:
		if model.endpointRestart != nil && model.endpointRestart.pending {
			return model, nil
		}
		if page, ok := model.pages[ui.PageSetup].(*setuppage.Model); !ok || !page.Automatic() || page.Busy() {
			return model, nil
		}
		model.status.SetupRequired = false
		model.setupObserved = true
		model.setupReturn = ""
		model.activateOverview()
		return model, nil
	case setuppage.CompletedMsg:
		model.status.SetupRequired = !typed.Status.Complete
		model.setupObserved = true
		if typed.Status.Complete {
			model.setupReturn = ""
			model.activateOverview()
			if typed.Status.RestartRequired {
				model.modal = NewDetail(ui.RestartRequiredTitle, ui.RestartRequiredBody)
			}
		}
		return model, nil
	case setuppage.CancelledMsg:
		if model.setupReturn != "" {
			model.active = model.setupReturn
			model.focus = ui.Focus{Area: ui.FocusContent, Page: model.setupReturn}
			model.setupReturn = ""
		}
		return model, nil
	case ui.CoreObservedMsg:
		model.core = typed.Core
		model.syncOverview()
		model.syncSystem()
		return model, model.syncSystemPorts()
	case ui.RuntimeRevisionMsg:
		model.status.Revision = max(model.status.Revision, typed.Revision)
		model.syncOverview()
		model.syncSystem()
		return model, nil
	case ui.DiscardPreparedUpdateMsg:
		discard := model.discardPrepared
		return model, func() tea.Msg {
			if discard != nil {
				return discardPreparedResultMsg{err: discard(typed.Prepared)}
			}
			return discardPreparedResultMsg{err: fmt.Errorf("prepared update cleanup unavailable")}
		}
	case discardPreparedResultMsg:
		if typed.err != nil {
			model.recordActionOutcome(ui.ActionIntentMsg{Action: ui.ActionUpdateMihari, Title: "Prepared update cleanup"}, typed)
		}
		return model, nil
	case ui.ActionIntentMsg:
		if !model.snapshotActionReady(typed) {
			return model, typed.Cancel
		}
		return model.handleActionIntent(typed)
	case ui.CompleteUninstallConfirmedMsg:
		model.preparedUninstall = true
		model.deleteUnmatchedCommand = typed.DeleteUnmatchedCommand
		return model, tea.Quit
	case actionExecuteMsg:
		if !model.snapshotActionReady(typed.Intent) {
			return model, typed.Intent.Cancel
		}
		model.refreshAfterOperation(typed.Intent.Page)
		return model.executeAction(typed.Intent)
	case actionCompletedMsg:
		delete(model.pendingActions, typed.Intent.Key)
		if len(model.pendingActions) == 0 {
			model.globalState = ""
		} else {
			model.globalState = ui.StatePending
		}
		if typed.Intent.Action == ui.ActionUpdateMihari && typed.Intent.Cancel != nil {
			page, ok := model.pages[ui.PageSystem].(*systempage.Model)
			if !ok || model.active != ui.PageSystem || !page.AcceptsMihariPreparation(typed.Intent.Key) {
				return model, typed.Intent.Cancel
			}
		}
		if typed.Intent.Action == ui.ActionCompleteUninstall {
			if confirmed, ok := typed.Result.(ui.CompleteUninstallConfirmedMsg); ok {
				model.preparedUninstall = true
				model.deleteUnmatchedCommand = confirmed.DeleteUnmatchedCommand
				return model, tea.Quit
			}
			if next, ok := typed.Result.(ui.ActionIntentMsg); ok && next.Action == ui.ActionCompleteUninstall {
				delete(model.pendingActions, typed.Intent.Key)
				if len(model.pendingActions) == 0 {
					model.globalState = ""
				}
				return model.handleActionIntent(next)
			}
		}
		model.recordActionOutcome(typed.Intent, typed.Result)
		model.refreshAfterOperation(typed.Intent.Page)
		var pageCmd tea.Cmd
		if typed.Result != nil {
			var next tea.Model
			next, pageCmd = model.dispatchPageTo(typed.Intent.Page, typed.Result)
			model = next.(Model)
		}
		cmds := []tea.Cmd{pageCmd, model.spinnerCmdIfNeeded()}
		// Service mutations change OS state immediately; refresh the top-right badge now.
		if isOSServiceAction(typed.Intent.Action) {
			cmds = append(cmds, model.loadRootServiceStatus())
		}
		return model, tea.Batch(cmds...)
	case startSpinnerTickMsg:
		// Real tea.Tick starts here so executeAction's Batch stays non-blocking.
		if typed.gen != model.spinGen || !model.needsSpinner() {
			if typed.gen == model.spinGen {
				model.spinning = false
			}
			return model, nil
		}
		model.spinning = true
		return model, spinnerTick(typed.gen)
	case spinnerTickMsg:
		if typed.gen != model.spinGen {
			return model, nil
		}
		model.now = typed.t
		if page, ok := model.pages[ui.PageSetup].(*setuppage.Model); ok {
			page.ObserveTime(typed.t)
		}
		if model.needsSpinner() {
			model.spinning = true
			return model, spinnerTick(typed.gen)
		}
		model.spinning = false
		return model, nil
	case ui.GlobalStateMsg:
		model.globalState = typed.State
		return model, model.spinnerCmdIfNeeded()
	case OperationRecordMsg:
		model.recordOperation(typed.Record)
		return model, nil
	case tea.WindowSizeMsg:
		model.width, model.height = typed.Width, typed.Height
		model.resizePages()
		if page, ok := model.pages[model.active].(*trafficpage.Model); ok && Classify(model.width, model.height) != ui.TooSmall {
			return model, page.RefreshSize()
		}
		return model, nil
	case ui.FocusRailMsg:
		model.focus = ui.Focus{Area: ui.FocusRail, Page: model.active}
		return model, nil
	case ui.InputModeMsg:
		model.inputMode = typed.Mode
		return model, nil
	case ui.RouteRequestMsg:
		if typed.Page != ui.PageSetup {
			return model, nil
		}
		discard := model.clearSystemDoneIfLeaving(model.active)
		model.setupReturn = model.active
		model.active = ui.PageSetup
		model.focus = ui.Focus{Area: ui.FocusContent, Page: ui.PageSetup}
		if page, ok := model.pages[ui.PageSetup].(*setuppage.Model); ok {
			page.SetAutomatic(false)
			page.ObserveDaemon(model.status, model.core)
			load := setupCommand(page.Load())
			return model, tea.Batch(discard, load, model.spinnerCmdIfNeeded())
		}
		return model, discard
	case ui.ConfirmationRequestMsg:
		model.modal = NewConfirmation(typed.Title, typed.Object, typed.Impact, typed.Rollback)
		model.confirmationCmd = typed.OnConfirm
		model.confirmationCancel = nil
		return model, nil
	case ui.OpenHelpMsg:
		return model.openHelp()
	case ui.OpenPageSettingsMsg:
		if typed.Page != model.active || model.modal != nil || model.pageSettings != nil ||
			(model.diagnosticWindow != nil && model.diagnosticWindow.open) ||
			(model.installation != nil && model.installation.visible) ||
			(model.exportLogs != nil && !model.exportLogs.Closed()) {
			return model, nil
		}
		model.pageSettings = newPageSettings(model.active, model.preferences)
		return model, nil
	}

	key, isKey := message.(tea.KeyPressMsg)
	if !isKey {
		return model.dispatchPage(message)
	}
	if key.String() == "ctrl+c" {
		return model, tea.Quit
	}
	if model.modal != nil {
		if model.modal.kind == modalMihariUpdate && Classify(model.width, model.height) == ui.TooSmall && key.String() != "esc" {
			return model, nil
		}
		switch model.modal.Update(key) {
		case ModalCopy:
			return model, model.modal.copyCommand()
		case ModalClose:
			cancel := model.confirmationCancel
			model.modal = nil
			model.confirmationCmd = nil
			model.confirmationCancel = nil
			return model, cancel
		case ModalConfirm:
			command := model.confirmationCmd
			model.confirmationCancel = nil
			result := ModalConfirmedMsg{Title: model.modal.title, Object: model.modal.object}
			model.modal = nil
			model.confirmationCmd = nil
			if command != nil {
				return model, command
			}
			return model, func() tea.Msg { return result }
		}
		return model, nil
	}
	if model.active == ui.PageSetup {
		return model.dispatchPage(message)
	}
	name := key.String()
	if page, ok := model.pages[model.active].(*trafficpage.Model); ok && (page.Editing() || page.MenuOpen() || page.DetailOpen()) {
		if Classify(model.width, model.height) == ui.TooSmall && name != "esc" {
			return model, nil
		}
		if name == "?" {
			return model.openHelp()
		}
		return model.dispatchPage(message)
	}
	if page, ok := model.pages[model.active].(*logspage.Model); ok && page.HasLevelDialog() {
		if Classify(model.width, model.height) == ui.TooSmall && name != "esc" {
			return model, nil
		}
		return model.dispatchPage(message)
	}
	if model.active == ui.PageSubscriptions {
		if page, ok := model.pages[ui.PageSubscriptions].(*subscriptionspage.Model); ok && page.HasDialog() {
			return model.dispatchPage(message)
		}
	}
	if name == "?" && model.inputMode != ui.InputText {
		return model.openHelp()
	}
	if name == "q" && model.inputMode != ui.InputText {
		model.quitting = true
		return model, tea.Quit
	}
	if Classify(model.width, model.height) == ui.TooSmall {
		return model, nil
	}
	if name == "ctrl+f" {
		if page, ok := model.pages[model.active].(ui.SearchFocusable); ok {
			if _, focused := page.FocusSearch(); focused {
				model.focus = ui.Focus{Area: ui.FocusContent, Page: model.active}
				// Publish text ownership synchronously; a fast digit key must not navigate.
				model.inputMode = ui.InputText
			}
			return model, nil
		}
	}
	if page, ok := model.pages[model.active].(ui.HelpModeProvider); ok && page.HelpMode() == ui.ModeRouting {
		return model.dispatchPage(message)
	}
	if name == "f4" {
		if page, ok := model.pages[model.active].(ui.HelpModeProvider); ok && page.HelpMode() != "" && page.HelpMode() != ui.ModeSearch {
			return model.dispatchPage(message)
		}
		model.pageSettings = newPageSettings(model.active, model.preferences)
		return model, nil
	}
	// Digit keys 1–9 jump straight to the matching rail page while the focus is
	// not in a text input (search box / form). InputText mode passes digits
	// through to the focused field, so this never fires there. Digits past the
	// rail length are ignored by the bounds check.
	if model.inputMode == ui.InputNavigation {
		if n, ok := railDigit(name); ok && n >= 1 && n <= len(model.rail) {
			prev := model.active
			model.railIndex = n - 1
			return model.landRailPage(prev)
		}
	}
	if model.focus.Area == ui.FocusRail {
		return model.updateRail(name)
	}
	return model.dispatchPage(message)
}

func (model Model) openHelp() (Model, tea.Cmd) {
	mode := ""
	if page, ok := model.pages[model.active].(ui.HelpModeProvider); ok {
		mode = page.HelpMode()
	}
	body := ui.RenderHelp(model.active, mode)
	if page, ok := model.pages[model.active].(ui.HelpContentProvider); ok {
		body = page.HelpContent()
	}
	model.modal = NewHelp(ui.HelpTitle+" · "+ui.PageLabel(model.active), body)
	return model, nil
}

// applySessionEvent reconciles daemon observations and resumes setup across owner changes.
func (model *Model) applySessionEvent(event session.Event) tea.Cmd {
	if model.ignoresPreRestartEvent(event) {
		return nil
	}
	if model.refreshSession != nil && !model.refreshSession.Valid(event) {
		return nil
	}
	if event.Scheduled && model.statusEpochKnown && event.Epoch != model.statusEpoch {
		return nil
	}
	if event.Kind == session.EventSnapshotLoading {
		model.observeSnapshotState(event)
		if !model.suppressSharedSync {
			model.syncOverview()
		}
		return model.spinnerCmdIfNeeded()
	}
	stateChanged := model.observeSnapshotState(event)
	if model.unchangedSnapshot(event) {
		if stateChanged && !model.suppressSharedSync {
			model.syncOverview()
		}
		if event.Kind == session.EventWebGUI {
			if page, ok := model.pages[ui.PageWebGUI].(*webguipage.Model); ok {
				return tea.Batch(page.ConfirmSnapshot(), model.spinnerCmdIfNeeded())
			}
		}
		if event.Kind == session.EventProxies {
			if page, ok := model.pages[ui.PageProxies].(*proxypage.Model); ok {
				page.ObserveSnapshot(event.Proxies, event.ObservedAt, nil)
			}
		}
		return model.spinnerCmdIfNeeded()
	}
	if model.streamSeen != nil {
		switch event.Kind {
		case session.EventTraffic, session.EventMemory, session.EventConnections, session.EventLog:
			model.streamSeen[event.Kind] = true
		}
	}
	var command tea.Cmd
	model.monitor.Observe(event)
	// Only push-stream events carry a non-zero ObservedAt; non-stream events
	// are synthesized locally (zero ObservedAt), so this freezes at the last push.
	if !event.ObservedAt.IsZero() {
		model.lastObservedAt = event.ObservedAt
	}
	switch event.Kind {
	case session.EventStatus:
		statusEpochAdvanced := !model.statusEpochKnown || event.Epoch > model.statusEpoch
		if model.statusEpochKnown && (event.Epoch < model.statusEpoch || (!statusEpochAdvanced && event.Status.Revision < model.status.Revision)) {
			break
		}
		if statusEpochAdvanced && model.statusEpochKnown {
			if p, ok := model.pages[ui.PageTraffic].(*trafficpage.Model); ok {
				p.ResetOwner()
			}
			model.preferencesLoaded = false
		}
		model.statusEpoch = event.Epoch
		model.statusEpochKnown = true
		currentLoggingCapability := slices.Contains(event.Status.Capabilities, protocol.CapabilityLogging)
		loggingEpochAdvanced := event.Epoch > model.loggingEpoch
		if loggingEpochAdvanced {
			model.resetLogging(event.Epoch)
		}
		if event.Epoch == model.loggingEpoch {
			switch {
			case !currentLoggingCapability && !loggingEpochAdvanced && model.loggingLoaded:
				model.resetLogging(event.Epoch)
			case currentLoggingCapability && model.loggingRevision != nil && event.Status.Revision > *model.loggingRevision:
				if model.loggingLoaded {
					model.resetLogging(event.Epoch)
				}
				revision := event.Status.Revision
				model.loggingRevision = &revision
			}
		}
		previousPID := model.status.PID
		if model.refreshSession != nil && model.statusEpochKnown && model.status.PID > 0 && (previousPID != event.Status.PID || !model.status.StartedAt.Equal(event.Status.StartedAt)) {
			model.resetRuntimeSnapshots(true)
		}
		model.status = event.Status
		if model.refreshSession != nil {
			for _, kind := range observedSnapshots {
				state := model.snapshotStates[kind]
				if !slices.Contains(event.Status.Capabilities, session.SnapshotCapability(kind)) {
					state.Pending = false
					state.Failure = "not supported"
				}
				model.setSnapshotState(kind, state)
			}
		}
		if page, ok := model.pages[ui.PageProxies].(*proxypage.Model); ok {
			page.SetRoutingAvailable(slices.Contains(event.Status.Capabilities, protocol.CapabilityRouting), event.Epoch)
		}
		if page, ok := model.pages[ui.PageSetup].(*setuppage.Model); ok {
			page.ObserveDaemon(model.status, model.core)
			if model.active == ui.PageSetup && page.WaitingRestart() && !page.Busy() && (statusEpochAdvanced || previousPID != event.Status.PID) {
				command = setupCommand(page.Load())
			}
		}
		if model.connected && event.Status.Health != "degraded" {
			model.daemonHint = ""
		}
		if page, ok := model.pages[ui.PageWebGUI].(*webguipage.Model); ok {
			page.SetCapabilities(event.Status.Capabilities)
		}
		model.setupObserved = true
		if event.Status.SetupRequired && (model.endpointRestart == nil || !model.endpointRestart.pending) {
			entering := model.active != ui.PageSetup
			discard := model.clearSystemDoneIfLeaving(model.active)
			model.setupReturn = ""
			model.active = ui.PageSetup
			model.focus = ui.Focus{Area: ui.FocusContent, Page: ui.PageSetup}
			if entering {
				if page, ok := model.pages[ui.PageSetup].(*setuppage.Model); ok {
					page.SetAutomatic(true)
					page.ObserveDaemon(model.status, model.core)
					command = tea.Batch(discard, setupCommand(page.Load()))
				}
			}
		}
		// Refresh network strip when status/capabilities land after connect.
		if model.connected && model.refreshSession == nil {
			command = tea.Batch(command, model.loadNetworkStatus())
		}
	case session.EventTraffic:
		model.traffic = event.Traffic
	case session.EventMemory:
		model.memory = event.Memory
	case session.EventConnections:
		model.connections = event.Connections
		if page, ok := model.pages[ui.PageConnections].(*connectionspage.Model); ok {
			page.Observe(event.Connections, event.ObservedAt)
		}
	case session.EventSystemProxy, session.EventTUN, session.EventEgress, session.EventOnboarding:
		model.applySharedNetwork(event)
	case session.EventCore:
		if model.statusEpochKnown && event.Epoch != 0 && event.Epoch < model.statusEpoch {
			break
		}
		if event.Err != nil {
			if page, ok := model.pages[ui.PageProxies].(*proxypage.Model); ok {
				page.InvalidateGroups()
			}
			break
		}
		if model.core.PID != event.Core.PID || !model.core.StartedAt.Equal(event.Core.StartedAt) || model.core.Restarts != event.Core.Restarts {
			if page, ok := model.pages[ui.PageProxies].(*proxypage.Model); ok {
				page.InvalidateGroups()
			}
		}
		if model.refreshSession != nil && model.core.Schema != "" && (model.core.PID != event.Core.PID || !model.core.StartedAt.Equal(event.Core.StartedAt) || model.core.Restarts != event.Core.Restarts) {
			model.resetRuntimeSnapshots(false)
		}
		model.core = event.Core
		if page, ok := model.pages[ui.PageSetup].(*setuppage.Model); ok {
			page.ObserveDaemon(model.status, model.core)
		}
	case session.EventSubscriptions:
		if event.Err != nil {
			break
		}
		model.subscriptions = event.Subscriptions
		if page, ok := model.pages[ui.PageSubscriptions].(*subscriptionspage.Model); ok {
			page.SetSubscriptions(event.Subscriptions)
		}
	case session.EventProxies:
		if model.statusEpochKnown && event.Epoch < model.statusEpoch {
			break
		}
		if page, ok := model.pages[ui.PageProxies].(*proxypage.Model); ok {
			page.ObserveSnapshot(event.Proxies, event.ObservedAt, event.Err)
		}
		if event.Err == nil && !model.proxyNamesChecked {
			model.proxyNamesChecked = true
			model.proxyNamesPending = append([]string(nil), event.Proxies.DuplicateNames...)
		}
		model.showDuplicateNames()
	case session.EventRouting:
		if page, ok := model.pages[ui.PageProxies].(*proxypage.Model); ok {
			if event.Err != nil {
				page.RoutingUnavailable(event.Epoch)
			} else {
				page.SetRouting(event.Routing, event.Epoch)
			}
		}
	case session.EventPreferences:
		if model.statusEpochKnown && event.Epoch != 0 && event.Epoch < model.statusEpoch {
			break
		}
		if event.Err != nil {
			break
		}
		model.applyPreferences(event.Preferences)
		if page, ok := model.pages[ui.PageLogs].(*logspage.Model); ok {
			page.SetPreferences(event.Preferences)
		}
	case session.EventRules:
		if event.Err != nil {
			break
		}
		if page, ok := model.pages[ui.PageRules].(*rulespage.Model); ok {
			page.SetRules(event.Rules)
		}
	case session.EventRuleProviders:
		if event.Err != nil {
			break
		}
		if page, ok := model.pages[ui.PageRules].(*rulespage.Model); ok {
			page.SetProviders(event.RuleProviders)
		}
	case session.EventWebGUI:
		if event.Err != nil {
			break
		}
		command = tea.Batch(command, model.applySharedWebGUI(event.WebGUI))
	case session.EventLogging:
		if event.Err != nil {
			break
		}
		model.observeLogging(event.Epoch, event.Logging)
	case session.EventLog:
		if page, ok := model.pages[ui.PageLogs].(*logspage.Model); ok {
			page.Observe(event.Log, event.ObservedAt)
		}
	case session.EventConnected:
		if page, ok := model.pages[ui.PageSubscriptions].(*subscriptionspage.Model); ok {
			command = tea.Batch(command, page.ObserveConnection(true))
		}
		model.connected = true
		model.stale = false
		model.reconnecting = false
		model.mutationsEnabled = true
		model.setLogsStale(false)
		model.globalState = ui.StateReconnected
		if model.status.Health != "degraded" {
			model.daemonHint = ""
		}
		if model.refreshSession == nil {
			command = tea.Batch(command, model.loadNetworkStatus())
		}
	case session.EventReconnecting:
		model.preferencesLoaded = false
		model.preferencesGeneration++
		if page, ok := model.pages[ui.PageSubscriptions].(*subscriptionspage.Model); ok {
			command = tea.Batch(command, page.ObserveConnection(false))
		}
		if page, ok := model.pages[ui.PageProxies].(*proxypage.Model); ok {
			page.SetRoutingAvailable(false, event.Epoch)
			page.InvalidateGroups()
		}
		if event.Epoch > model.loggingEpoch {
			model.resetLogging(event.Epoch)
		}
		model.connected = false
		model.stale = true
		model.reconnecting = true
		model.mutationsEnabled = false
		model.globalState = ui.StateStale
		model.daemonHint = sanitizeDaemonDialError(event.Err)
		if model.serviceLoaded && model.serviceStatus == service.StatusRunning && event.Err != nil {
			model.daemonHint = joinHints(model.daemonHint, ui.ServiceRunningUnreachable)
		}
		model.setLogsStale(true)
		model.systemProxyOK = false
		model.tunOK = false
		if page, ok := model.pages[ui.PageConnections].(*connectionspage.Model); ok {
			if model.refreshSession == nil {
				page.ResetSession()
			}
		}
	case session.EventTerminalError:
		if page, ok := model.pages[ui.PageSubscriptions].(*subscriptionspage.Model); ok {
			command = tea.Batch(command, page.ObserveConnection(false))
		}
		if page, ok := model.pages[ui.PageProxies].(*proxypage.Model); ok {
			page.SetRoutingAvailable(false, event.Epoch)
			page.InvalidateGroups()
		}
		model.connected = false
		model.stale = true
		model.reconnecting = false
		model.mutationsEnabled = false
		model.globalState = ui.StateStale
		model.setLogsStale(true)
		model.systemProxyOK = false
		model.tunOK = false
		if page, ok := model.pages[ui.PageConnections].(*connectionspage.Model); ok {
			if model.refreshSession == nil {
				page.ResetSession()
			}
		}
	}
	// Transient reconnect banner clears once live data resumes.
	if model.globalState == ui.StateReconnected && event.Kind != session.EventConnected {
		model.globalState = ""
	}
	if model.suppressSharedSync {
		return command
	}
	model.syncSystem()
	model.syncOverview()
	if page, ok := model.pages[ui.PageSystem].(*systempage.Model); ok {
		command = tea.Batch(command, page.SyncStartupNetwork())
	}
	return tea.Batch(command, model.syncSystemPorts(), model.spinnerCmdIfNeeded())
}

func (model *Model) resetLogging(epoch uint64) {
	if model == nil || epoch < model.loggingEpoch {
		return
	}
	if epoch > model.loggingEpoch {
		model.loggingRevision = nil
	}
	model.loggingEpoch = epoch
	model.loggingLoaded = false
	model.loggingStatus = protocol.LoggingStatus{}
	if model.loggingApply != nil {
		model.loggingApply.Submit(logging.BootstrapConfig())
	}
	model.syncSystemLogging()
}

func (model *Model) observeLogging(epoch uint64, status protocol.LoggingStatus) bool {
	if model == nil || epoch != model.loggingEpoch {
		return false
	}
	if model.loggingRevision != nil && status.Revision < *model.loggingRevision {
		return false
	}
	cfg, err := logging.ConfigFromFields(status.Level, status.MaxSizeMB, status.MaxFiles)
	if err != nil {
		return false
	}
	revision := status.Revision
	model.loggingRevision = &revision
	model.loggingLoaded = true
	model.loggingStatus = status
	if status.Revision > model.status.Revision {
		model.status.Revision = status.Revision
		model.syncSystem()
		model.syncOverview()
	}
	if model.loggingApply != nil {
		model.loggingApply.Submit(cfg)
	}
	model.syncSystemLoggingStatus(status, true)
	return true
}

func (model *Model) syncSystemLogging() {
	model.syncSystemLoggingStatus(protocol.LoggingStatus{}, false)
}

func (model *Model) syncSystemLoggingStatus(status protocol.LoggingStatus, available bool) {
	page := model.pages[ui.PageSystem]
	if page == nil {
		return
	}
	leavingLoggingEdit := false
	if !available && model.active == ui.PageSystem && model.inputMode == ui.InputText {
		if provider, ok := page.(ui.HelpModeProvider); ok {
			switch provider.HelpMode() {
			case ui.ModeLoggingEdit, ui.ModeLoggingLevel, ui.ModeLoggingApplying:
				leavingLoggingEdit = true
			}
		}
	}
	updated, _ := page.Update(ui.LoggingSyncMsg{Epoch: model.loggingEpoch, Status: status, Available: available})
	model.pages[ui.PageSystem] = updated
	if leavingLoggingEdit {
		model.inputMode = ui.InputNavigation
	}
	system, ok := updated.(*systempage.Model)
	if !ok {
		return
	}
	localAvailable := model.loggingHealth != nil && model.loggingHealth.Available()
	system.SetLocalLoggingAvailable(localAvailable)
}

func (model Model) loadNetworkStatus() tea.Cmd {
	client := model.networkClient
	if client == nil || !model.connected || model.status.StartupNetwork.Applying() {
		return nil
	}
	ctx := model.pageCtx
	egressEnabled, daemonPID, epoch := slices.Contains(model.status.Capabilities, protocol.CapabilityEgress), model.status.PID, model.statusEpoch
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		proxy, proxyErr := client.SystemProxy(ctx)
		tun, tunErr := client.Tun(ctx)
		result := networkStatusMsg{proxy: proxy, proxyErr: proxyErr, tun: tun, tunErr: tunErr, egressPID: daemonPID, egressEpoch: epoch}
		if egress, ok := client.(interface {
			Egress(context.Context) (protocol.EgressStatus, error)
		}); ok && egressEnabled {
			if status, err := egress.Egress(ctx); err == nil {
				result.egress = &status
			}
		}
		return result
	}
}

// Route reports the root-level route currently presented to the user.
func (model Model) Route() ui.PageID { return model.active }

// SetupComplete reports an authoritative completed onboarding state.
func (model Model) SetupComplete() bool { return model.setupObserved && !model.status.SetupRequired }

func (model *Model) activateOverview() {
	model.active = ui.PageOverview
	model.focus = ui.Focus{Area: ui.FocusRail, Page: ui.PageOverview}
	for index, page := range model.rail {
		if page == ui.PageOverview {
			model.railIndex = index
			break
		}
	}
}

func (model *Model) setLogsStale(stale bool) {
	if page, ok := model.pages[ui.PageLogs].(*logspage.Model); ok {
		page.SetStale(stale)
	}
}

// recordActionOutcome appends a completed action to the Recent operations
// ledger. A result reporting no error — including nil and results that do not
// implement Err() — is recorded as Succeeded; an error is recorded as Failed.
func (model *Model) recordActionOutcome(intent ui.ActionIntentMsg, result tea.Msg) {
	model.recordOperation(newOperationRecord(intent, result, time.Now()))
}

func (model *Model) recordOperation(operation ui.OperationRecord) {
	model.operations = append(model.operations, operation)
	if len(model.operations) > 50 {
		model.operations = append([]ui.OperationRecord(nil), model.operations[len(model.operations)-50:]...)
	}
	model.syncOverview()
}

func (model *Model) syncOverview() {
	page, ok := model.pages[ui.PageOverview].(*overview.Model)
	if !ok {
		return
	}
	monitorSnap := model.monitor.Snapshot()
	if model.snapshotStates != nil {
		monitorSnap.ConnectionsUnknown = !model.streamSeen[session.EventConnections]
		monitorSnap.TrafficUnknown = !model.streamSeen[session.EventTraffic]
		monitorSnap.MemoryUnknown = !model.streamSeen[session.EventMemory]
	}
	snap := overview.Snapshot{
		Status: model.status, Core: model.core, Subscriptions: model.subscriptions,
		TrackLoading: model.snapshotStates != nil,
		CoreState:    model.snapshotStates[session.EventCore], SubscriptionState: model.snapshotStates[session.EventSubscriptions],
		WebGUIState: model.snapshotStates[session.EventWebGUI], SystemProxyState: model.snapshotStates[session.EventSystemProxy], TUNState: model.snapshotStates[session.EventTUN],
		Monitor: monitorSnap, Operations: model.operations,
		ServiceStatus: model.serviceStatus, ServiceLoaded: model.serviceLoaded,
		Connected: model.connected, MihariVersion: buildinfo.Version,
		Stale: monitorSnap.Stale, WebGUI: model.webGUI,
	}
	if model.systemProxyOK {
		proxy := model.systemProxy
		snap.SystemProxy = &proxy
	}
	if model.tunOK {
		tun := model.tunStatus
		snap.Tun = &tun
	}
	page.SetSnapshot(snap)
}

func (model *Model) syncSystem() {
	if page, ok := model.pages[ui.PageSystem].(*systempage.Model); ok {
		hadInputDialog := page.HasInputDialog()
		page.SetSnapshot(model.status, model.core)
		page.SetMutationsEnabled(model.mutationsEnabled)
		if hadInputDialog && !page.HasInputDialog() && model.active == ui.PageSystem && model.inputMode == ui.InputText {
			model.inputMode = ui.InputNavigation
		}
	}
}

func (model *Model) syncSystemPorts() tea.Cmd {
	page, ok := model.pages[ui.PageSystem].(*systempage.Model)
	if !ok {
		return nil
	}
	return page.SyncPortHolds()
}

// railDigit reports the 1-based rail position a digit key selects, or ok=false
// for non-single-digit keys. Callers bound the result against the rail length.
func railDigit(name string) (int, bool) {
	if len(name) != 1 || name[0] < '1' || name[0] > '9' {
		return 0, false
	}
	return int(name[0] - '0'), true
}

func (model Model) updateRail(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "up":
		model.railIndex = (model.railIndex + len(model.rail) - 1) % len(model.rail)
	case "down":
		model.railIndex = (model.railIndex + 1) % len(model.rail)
	case "enter":
		// Enter opens the selected page only when it has in-page keyboard
		// targets. Overview and unavailable stubs do not implement
		// ContentFocusable; parking focus there hides the rail footer and
		// swallows arrow keys.
		if _, ok := model.pages[model.active].(ui.ContentFocusable); !ok {
			return model, nil
		}
		model.focus = ui.Focus{Area: ui.FocusContent, Page: model.active}
		model.pages[model.active].FocusFirst()
		if model.refreshSession != nil && (model.active == ui.PageSystem || model.active == ui.PageWebGUI) {
			return model, nil
		}
		// System implements LoadStatus so Enter does not start another Mihari
		// or core version check, and does not cancel one already running.
		if page, ok := model.pages[model.active].(interface{ LoadStatus() tea.Cmd }); ok {
			return model, page.LoadStatus()
		}
		if page, ok := model.pages[model.active].(interface{ Load() tea.Cmd }); ok {
			return model, page.Load()
		}
		return model, nil
	default:
		return model, nil
	}
	return model.landRailPage(model.active)
}

// landRailPage applies the rail selection at model.railIndex: updates the active
// page and focus, clears stale System Done state when leaving, and refreshes
// page-owned snapshots when the rail lands on System or Web GUI. It is the shared
// tail of arrow-key rail movement and the 1–9 digit shortcuts (see railDigit), so
// both stay in sync on focus handling and preview Load() behavior.
func (model Model) landRailPage(prev ui.PageID) (tea.Model, tea.Cmd) {
	model.active = model.rail[model.railIndex]
	model.focus.Page = model.active
	// Digit jumps preserve FocusContent across enterable pages. Overview and
	// unavailable stubs are not ContentFocusable, so Enter cannot move into
	// them; landing there with leftover content focus would hide the rail
	// footer and swallow arrow keys.
	if _, ok := model.pages[model.active].(ui.ContentFocusable); !ok {
		model.focus.Area = ui.FocusRail
	}
	if prev == model.active {
		return model, nil
	}
	discard := model.clearSystemDoneIfLeaving(prev)
	// Refresh page-owned snapshots when the rail lands on the page so previews
	// are not empty until Enter. System (network/service, and a fresh Mihari
	// and core version check) and Web GUI (panels) both need this. Enter into
	// System calls LoadStatus and does not repeat those version checks.
	switch model.active {
	case ui.PageSystem, ui.PageWebGUI:
		if page, ok := model.pages[model.active].(interface{ Load() tea.Cmd }); ok {
			return model, tea.Batch(discard, page.Load())
		}
	}
	return model, discard
}

func (model *Model) clearSystemDoneIfLeaving(prev ui.PageID) tea.Cmd {
	if prev != ui.PageSystem {
		return nil
	}
	if page, ok := model.pages[ui.PageSystem].(*systempage.Model); ok {
		page.ClearDone()
		model.modal = nil
		model.confirmationCmd = nil
		model.confirmationCancel = nil
		return page.CancelMihariPreparation()
	}
	return nil
}

// dispatchPage delivers non-root messages to the active page.
// Keyboard focus is enforced by Update before keys reach here (rail keys never
// call this). Async Load/IO results must still land while the rail is focused,
// so the page preview can leave Loading… without requiring Enter.
func (model Model) dispatchPage(message tea.Msg) (tea.Model, tea.Cmd) {
	if origin, ok := message.(interface{ DiagnosticPage() ui.PageID }); ok && origin.DiagnosticPage() == ui.PageTraffic {
		return model.dispatchPageTo(ui.PageTraffic, message)
	}
	if model.refreshSession != nil {
		if origin, ok := message.(interface{ DiagnosticPage() ui.PageID }); ok {
			page := origin.DiagnosticPage()
			model.refreshAfterResult(page, message)
			return model.dispatchPageTo(page, message)
		}
	}
	return model.dispatchPageTo(model.active, message)
}

// dispatchPageTo delivers results to their owning page, including setup after navigation.
func (model Model) dispatchPageTo(id ui.PageID, message tea.Msg) (tea.Model, tea.Cmd) {
	page := model.pages[id]
	if page == nil {
		return model, nil
	}
	updated, command := page.Update(message)
	model.pages[id] = updated
	if id == ui.PageTraffic && model.active == id {
		model.inputMode = ui.InputNavigation
		if p, ok := updated.(*trafficpage.Model); ok && (p.Editing() || p.HelpMode() == ui.ModeSearch) {
			model.inputMode = ui.InputText
		}
	}
	if id == ui.PageSystem && model.active == id {
		if page, ok := updated.(*systempage.Model); ok && page.HasInputDialog() {
			model.inputMode = ui.InputText
		} else if provider, ok := updated.(ui.HelpModeProvider); ok && provider.HelpMode() == "" {
			model.inputMode = ui.InputNavigation
		}
	}
	if id == ui.PageSubscriptions && model.active == id {
		model.inputMode = ui.InputNavigation
		if page, ok := updated.(*subscriptionspage.Model); ok && page.HasDialog() {
			model.inputMode = ui.InputText
		}
	}
	if id == ui.PageSetup {
		return model, tea.Batch(setupCommand(command), model.spinnerCmdIfNeeded())
	}
	return model, command
}

func (model Model) handleActionIntent(intent ui.ActionIntentMsg) (tea.Model, tea.Cmd) {
	if model.endpointRestart != nil && model.endpointRestart.pending {
		return model, intent.Cancel
	}
	if intent.Action == ui.ActionUpdateMihari && intent.Cancel != nil {
		page, ok := model.pages[ui.PageSystem].(*systempage.Model)
		if !ok || model.active != ui.PageSystem || !page.AcceptsMihariPreparation(intent.Key) {
			return model, intent.Cancel
		}
	}

	if intent.Page == "" {
		intent.Page = model.active
	}
	if !knownAction(intent.Action) {
		model.globalState = ui.StateCapabilityLost
		return model, nil
	}
	if RequiresDaemon(intent.Action) {
		if !model.mutationsEnabled {
			model.globalState = ui.StateStale
			return model, intent.Cancel
		}
		if intent.Capability != "" && !slices.Contains(model.status.Capabilities, intent.Capability) {
			model.globalState = ui.StateCapabilityLost
			return model, intent.Cancel
		}
	}
	key := intent.Key
	if key == "" {
		key = string(intent.Action)
		intent.Key = key
	}
	if _, pending := model.pendingActions[key]; pending {
		model.globalState = ui.StatePending
		return model, model.spinnerCmdIfNeeded()
	}
	if RequiresConfirmation(intent.Action) {
		model.modal = NewConfirmation(intent.Title, intent.Object, intent.Impact, intent.Rollback)
		if intent.Action == ui.ActionUpdateMihari && intent.MihariUpdate != nil {
			model.modal = newMihariUpdateConfirmation(intent.Title, intent.Object, *intent.MihariUpdate)
		}
		model.confirmationCmd = func() tea.Msg { return actionExecuteMsg{Intent: intent} }
		model.confirmationCancel = intent.Cancel
		return model, nil
	}
	return model.executeAction(intent)
}

func (model Model) executeAction(intent ui.ActionIntentMsg) (tea.Model, tea.Cmd) {
	if model.endpointRestart != nil && model.endpointRestart.pending {
		return model, intent.Cancel
	}
	if intent.Action == ui.ActionUpdateMihari && intent.Cancel != nil {
		page, ok := model.pages[ui.PageSystem].(*systempage.Model)
		if !ok || model.active != ui.PageSystem || !page.AcceptsMihariPreparation(intent.Key) {
			return model, intent.Cancel
		}
	}

	if intent.Execute == nil {
		model.globalState = ui.StateCapabilityLost
		return model, nil
	}
	model.pendingActions[intent.Key] = intent.Action
	model.globalState = ui.StatePending
	page := intent.Page
	if page == "" {
		page = model.active
	}
	// Arm row-local braille progress on the origin page before the work cmd runs.
	var pageCmd tea.Cmd
	var next tea.Model
	next, pageCmd = model.dispatchPageTo(page, ui.ActionPendingMsg{Page: page, Action: intent.Action, Key: intent.Key})
	model = next.(Model)
	exec := func() tea.Msg {
		return actionCompletedMsg{Intent: intent, Result: intent.Execute()}
	}
	return model, tea.Batch(pageCmd, exec, model.spinnerCmdIfNeeded())
}

// needsSpinner reports visible setup work or pending shell actions that need animation.
func (model Model) needsSpinner() bool {
	if model.refreshSession != nil && (!model.stale || model.reconnecting) && model.active != ui.PageSetup {
		// The status bar also shows these first reads on pages without snapshots.
		for _, kind := range []session.EventKind{session.EventCore, session.EventSubscriptions} {
			state := model.snapshotStates[kind]
			if state.Pending && !state.Loaded && state.Failure == "" {
				return true
			}
		}
		for _, kind := range pageSnapshots(model.active) {
			if model.snapshotStates[kind].Pending {
				return true
			}
		}
	}
	if model.active == ui.PageSetup {
		if page, ok := model.pages[ui.PageSetup].(*setuppage.Model); ok && page.Busy() {
			return true
		}
	}
	return len(model.pendingActions) > 0 || model.globalState == ui.StatePending
}

// spinnerCmdIfNeeded schedules a spinner tick when pending work exists.
// If a loop is already running (spinning), returns nil so only one generation is active.
// A new generation is started only when spinning is false (idle → pending).
// Idle models clear spinning and return nil.
func (model *Model) spinnerCmdIfNeeded() tea.Cmd {
	if !model.needsSpinner() {
		model.spinning = false
		return nil
	}
	if model.spinning {
		return nil
	}
	model.spinGen++
	gen := model.spinGen
	model.spinning = true
	// Instant message first so Batch expansion in tests does not block on tea.Tick.
	return func() tea.Msg { return startSpinnerTickMsg{gen: gen} }
}

func (model Model) statusBarData() ui.StatusBarData {
	snap := model.monitor.Snapshot()
	data := ui.StatusBarData{
		CoreStatus:          model.core.Status,
		CoreVersion:         model.core.Version,
		Subscription:        activeSubscriptionName(model.subscriptions),
		SubscriptionCompact: activeSubscriptionNameCompact(model.subscriptions),
		Connections:         snap.Connections,
		UploadRate:          snap.UploadRate,
		DownloadRate:        snap.DownloadRate,
		MemoryInUse:         snap.MemoryInUse,
		Stale:               snap.Stale,
		RightStatus:         model.statusBarRightStatus(),
	}
	if model.snapshotStates != nil {
		if state := model.snapshotStates[session.EventCore]; !state.Loaded {
			data.CorePlaceholder = "Core: " + ui.RenderPendingLabel(model.theme, model.now, ui.LoadingLabel)
			if state.Failure != "" {
				data.CorePlaceholder = "Core: Unavailable"
			}
		}
		if state := model.snapshotStates[session.EventSubscriptions]; !state.Loaded {
			data.Subscription = "Subscription: " + ui.RenderPendingLabel(model.theme, model.now, ui.LoadingLabel)
			if state.Failure != "" {
				data.Subscription = "Subscription: Unavailable"
			}
			data.SubscriptionCompact = data.Subscription
		}
		data.ConnectionsUnknown = !model.streamSeen[session.EventConnections]
		data.TrafficUnknown = !model.streamSeen[session.EventTraffic]
		data.MemoryUnknown = !model.streamSeen[session.EventMemory]
	}
	return data
}

// statusBarRightStatus builds the top-right dual badge: Service (OS) + Daemon (IPC).
//
//	Service: not installed | stopped | running | unknown
//	Daemon:  Connected | Reconnecting | Offline
//
// Always show known dimensions so the corner remains informative (including healthy).
func (model Model) statusBarRightStatus() string {
	servicePart := model.serviceRightLabel()
	daemonPart := model.daemonRightLabel()
	switch {
	case servicePart != "" && daemonPart != "":
		return servicePart + ui.StatusRightJoin + daemonPart
	case servicePart != "":
		return servicePart
	default:
		return daemonPart
	}
}

func (model Model) serviceRightLabel() string {
	if !model.serviceLoaded {
		return ""
	}
	switch model.serviceStatus {
	case service.StatusNotInstalled:
		return ui.StatusServiceNotInstalled
	case service.StatusStopped:
		return ui.StatusServiceStopped
	case service.StatusRunning:
		return ui.StatusServiceRunning
	default:
		return ui.StatusServiceUnknown
	}
}

func (model Model) daemonRightLabel() string {
	if model.connected {
		return ui.StatusDaemonConnected
	}
	if model.reconnecting {
		return ui.StatusDaemonReconnecting
	}
	// Disconnected and not mid-retry (terminal error, closed session, or initial offline).
	if model.stale || model.monitor.Snapshot().Stale {
		return ui.StatusDaemonOffline
	}
	// Initial frame before any session event: treat as offline.
	return ui.StatusDaemonOffline
}

func activeSubscription(list protocol.SubscriptionList) (name string, upload, download, total int64) {
	if list.ActiveID == "" {
		return "", 0, 0, 0
	}
	for _, sub := range list.Subscriptions {
		if sub.ID == list.ActiveID {
			name := strings.TrimSpace(sub.Name)
			if name == "" {
				name = sub.ID
			}
			return name, sub.Upload, sub.Download, sub.Total
		}
	}
	return "", 0, 0, 0
}

func activeSubscriptionName(list protocol.SubscriptionList) string {
	name, upload, download, total := activeSubscription(list)
	if name == "" {
		return ""
	}
	return ui.FormatSubscriptionLabel(name, upload, download, total)
}

func activeSubscriptionNameCompact(list protocol.SubscriptionList) string {
	name, upload, download, total := activeSubscription(list)
	if name == "" {
		return ""
	}
	return ui.FormatSubscriptionLabelCompact(name, upload, download, total)
}

func (model Model) footerGlobalSegment() string {
	if summary := model.diagnosticResourceSummary(); summary != "" {
		return summary + " · F2 details"
	}
	if model.needsSpinner() {
		label := ui.GlobalStatePendingLabel
		if model.globalState != ui.StatePending && model.globalState != "" {
			if mapped := ui.GlobalStateLabel(model.globalState); mapped != "" {
				label = mapped
			}
		}
		return ui.RenderPendingLabel(model.theme, model.now, label)
	}
	if model.connected && model.status.Health == state.HealthDegraded && model.status.LastError != "" {
		return ui.DaemonDegradedLabel + " — " + diagnosticSingleLine(model.status.LastError)
	}
	label := ui.GlobalStateLabel(model.globalState)
	if model.globalState == ui.StateStale && !model.lastObservedAt.IsZero() {
		label += " · last observed " + model.lastObservedAt.Local().Format("15:04")
	}
	if model.globalState == ui.StateStale && model.daemonHint != "" {
		label += " — " + model.daemonHint
	}
	return label
}

func sanitizeDaemonDialError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "cannot find the file"),
		strings.Contains(msg, "no such file"),
		strings.Contains(msg, "connect: connection refused"),
		strings.Contains(msg, "pipe") && strings.Contains(msg, "not"):
		return ui.DaemonNotListening
	case strings.Contains(msg, "access is denied"),
		strings.Contains(msg, "permission denied"):
		return ui.DaemonConnectionDenied
	default:
		return ui.DaemonConnectionFailed
	}
}

func joinHints(parts ...string) string {
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			out = append(out, part)
		}
	}
	return strings.Join(out, " — ")
}

func stripServiceRunningUnreachable(hint string) string {
	hint = strings.ReplaceAll(hint, " — "+ui.ServiceRunningUnreachable, "")
	hint = strings.ReplaceAll(hint, ui.ServiceRunningUnreachable+" — ", "")
	if hint == ui.ServiceRunningUnreachable {
		return ""
	}
	return hint
}

// refreshDaemonHintForService appends or drops the running-but-unreachable
// suffix after a late service Status() poll. EventReconnecting may have
// snapshotted serviceLoaded=false on first open.
func (model *Model) refreshDaemonHintForService() {
	if model.daemonHint == "" {
		return
	}
	base := stripServiceRunningUnreachable(model.daemonHint)
	if model.serviceStatus == service.StatusRunning {
		model.daemonHint = joinHints(base, ui.ServiceRunningUnreachable)
		return
	}
	model.daemonHint = base
}

// View renders the active shell or setup layout and overlays the current modal.
func (model Model) View() tea.View {
	if model.pageSettings != nil && (model.diagnosticWindow == nil || !model.diagnosticWindow.open) {
		view := tea.NewView(model.pageSettings.view(model.width, model.height))
		view.AltScreen, view.WindowTitle = true, ui.AppName
		return view
	}
	if model.diagnosticWindow != nil && model.diagnosticWindow.open {
		view := tea.NewView(model.diagnosticWindow.view(model.width, model.height))
		view.AltScreen, view.WindowTitle = true, ui.AppName
		return view
	}
	if model.installation != nil && model.installation.visible {
		view := tea.NewView(model.installation.view(model.width, model.height))
		view.AltScreen = true
		view.WindowTitle = ui.AppName
		return view
	}
	if model.active != ui.PageSetup || Classify(model.width, model.height) != ui.TooSmall {
		if model.exportLogs != nil && !model.exportLogs.Closed() {
			view := tea.NewView(model.exportLogs.View(model.width, model.height))
			view.AltScreen, view.WindowTitle = true, ui.AppName
			return view
		}
		if model.modal != nil {
			view := tea.NewView(model.modal.View(model.width, model.height))
			view.AltScreen, view.WindowTitle = true, ui.AppName
			return view
		}
	}
	if model.active == ui.PageSetup {
		if Classify(model.width, model.height) == ui.TooSmall {
			view := tea.NewView(lipgloss.Place(model.width, model.height, lipgloss.Center, lipgloss.Center, model.theme.Title.Render(ui.ResizeRequired)+"\n"+model.theme.Muted.Render(ui.ResizeInstructions)))
			view.AltScreen = true
			return view
		}
		body := model.pages[ui.PageSetup].View()
		footer := ui.SetupFooter
		if page, ok := model.pages[ui.PageSetup].(ui.FooterHintProvider); ok {
			footer = page.FooterHints()
		}
		status := ui.RenderStatusBar(model.theme, model.statusBarData(), model.width, true)
		content := status + "\n" +
			model.theme.Content.Width(model.width).Height(max(1, model.height-2)).Render(body) + "\n" +
			model.theme.Footer.Width(model.width).Render(ui.FitFooter(footer, "", max(1, model.width-2)))
		view := tea.NewView(content)
		view.AltScreen = true
		view.WindowTitle = ui.AppName
		return view
	}
	layout := calculateLayout(model.width, model.height)
	var content string
	if layout.Class == ui.TooSmall {
		content = lipgloss.Place(model.width, model.height, lipgloss.Center, lipgloss.Center,
			model.theme.Title.Render(ui.ResizeRequired)+"\n"+model.theme.Muted.Render(ui.ResizeInstructions))
	} else {
		status := ui.RenderStatusBar(model.theme, model.statusBarData(), model.width, layout.Class == ui.Compact)
		// Keep the left column at a hard RailWidth so long monitor lines cannot
		// push the content pane past the terminal edge (which clips card borders).
		railNav := ui.RenderRail(model.theme, model.rail, model.railIndex, model.focus.Area == ui.FocusRail, layout.RailWidth, layout.RailNavHeight)
		left := railNav
		if layout.MonitorHeight > 0 {
			monitor := model.monitor.ViewFull(layout.RailWidth, layout.MonitorHeight)
			if model.refreshSession != nil && (!model.streamSeen[session.EventTraffic] || !model.streamSeen[session.EventMemory] || !model.streamSeen[session.EventConnections]) {
				monitor = model.viewWaitingMonitor(layout.RailWidth, layout.MonitorHeight)
			}
			left = lipgloss.JoinVertical(lipgloss.Left, railNav, monitor)
		}
		rail := lipgloss.NewStyle().Width(layout.RailWidth).MaxWidth(layout.RailWidth).Height(layout.ContentHeight).MaxHeight(layout.ContentHeight).Render(left)
		page := model.pages[model.active]
		if focused, ok := page.(ui.ContentFocusable); ok {
			focused.SetContentFocused(model.focus.Area == ui.FocusContent)
		}
		body := model.theme.Content.Width(layout.ContentWidth).MaxWidth(layout.ContentWidth).Height(layout.ContentHeight).Render(model.viewSnapshotBody(page))
		main := lipgloss.JoinHorizontal(lipgloss.Top, rail, body)
		footer := ui.FooterRail
		if model.focus.Area == ui.FocusContent {
			if hints, ok := page.(ui.FooterHintProvider); ok {
				footer = hints.FooterHints()
			} else {
				footer = ui.PageFooterHints(model.active)
			}
		}
		// Compact mode metrics live in the status bar — never append ViewSummary.
		settingsAvailable := true
		if p, ok := page.(ui.HelpModeProvider); ok {
			settingsAvailable = p.HelpMode() == "" || p.HelpMode() == ui.ModeSearch
		}
		if settingsAvailable && !strings.Contains(footer, "F4") {
			footer = "F4 settings  " + footer
		}
		// Prefer dropping middle shortcuts before ?/q and the global spinner segment.
		// Budget = width−2: the Footer style pads 1 cell each side (design S2),
		// so the full width would word-wrap candidate strings at the edge.
		footer = ui.FitFooter(footer, model.footerGlobalSegment(), max(1, model.width-2))
		content = status + "\n" + strings.TrimRight(main, "\n") + "\n" + model.theme.Footer.Width(model.width).MaxWidth(model.width).Render(footer)
		if stats, ok := page.(*trafficpage.Model); ok && stats.Editing() {
			content = ui.CenterOverlay(model.theme, content, stats.RangeDialog(model.width), model.width, model.height)
		} else if ok && stats.DetailOpen() {
			content = stats.OverlayDetails(content, model.width, model.height)
		}
	}
	view := tea.NewView(content)
	view.AltScreen = true
	view.WindowTitle = ui.AppName
	return view
}

// resizePages applies shell dimensions and gives setup its dedicated wizard area.
func (model Model) resizePages() {
	layout := calculateLayout(model.width, model.height)
	for _, page := range model.pages {
		page.SetSize(layout.ContentWidth, layout.ContentHeight)
	}
	if page := model.pages[ui.PageSetup]; page != nil {
		page.SetSize(max(1, model.width-2), max(1, model.height-2))
	}
}
