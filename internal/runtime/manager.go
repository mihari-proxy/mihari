package runtime

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mihari-proxy/mihari/internal/config"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/core"
	"github.com/mihari-proxy/mihari/internal/diagnostics"
	"github.com/mihari-proxy/mihari/internal/geoip"
	"github.com/mihari-proxy/mihari/internal/mihomo"
	"github.com/mihari-proxy/mihari/internal/observation"
	"github.com/mihari-proxy/mihari/internal/onboarding"
	"github.com/mihari-proxy/mihari/internal/platform"
	"github.com/mihari-proxy/mihari/internal/preferences"
	"github.com/mihari-proxy/mihari/internal/state"
	"github.com/mihari-proxy/mihari/internal/subscription"
	"github.com/mihari-proxy/mihari/internal/supervisor"
	"github.com/mihari-proxy/mihari/internal/sysproxy"
	"github.com/mihari-proxy/mihari/internal/traffic"
	"github.com/mihari-proxy/mihari/internal/tundetect"
)

type PreparedCore = core.PreparedCore

type CoreInstaller interface {
	Prepare(context.Context, core.InstallRequest) (core.PreparedCore, error)
	DetectVersion(context.Context, string) (string, error)
}

type CoreSupervisor interface {
	Run(context.Context) error
	Restart(context.Context) error
}

type Controller interface {
	Proxies(context.Context) (mihomo.Proxies, error)
	SelectProxy(context.Context, string, string) error
	DelayGroup(context.Context, string, string, int) (mihomo.Delays, error)
	DelayProxy(context.Context, string, string, int) (uint16, error)
	Connections(context.Context) (mihomo.Connections, error)
	CloseConnection(context.Context, string) error
	CloseAllConnections(context.Context) error
	Rules(context.Context) (mihomo.Rules, error)
	RuleProviders(context.Context) (mihomo.RuleProviders, error)
	UpdateRuleProvider(context.Context, string) error
	Configs(context.Context) (map[string]any, error)
	PatchConfigs(context.Context, map[string]any) error
	Stream(context.Context, mihomo.StreamKind, func(json.RawMessage) error) error
}

type Operation struct {
	ExecutionMode string
	ID            string
	Source        string
	IfRevision    *uint64
	Channel       *string
}

// GeoIPCandidate is the minimal prepared-pair contract used by the mutation coordinator.
type GeoIPCandidate interface {
	Identity() string
	Valid() bool
	Commit() error
	Cleanup()
}

// GeoIPService is the local lookup and health boundary used by the runtime.
type GeoIPService interface {
	Status() geoip.Status
	Lookup(netip.Addr) (geoip.Record, error)
}

type Options struct {
	ResolveTrafficProcesses func(context.Context, []platform.TrafficProcessRequest) map[string]platform.TrafficProcessMatch
	// TrafficPath is the daemon-owned SQLite history file.
	TrafficPath        string
	RecoveryOnly       bool
	AuthResetAllowed   bool
	BusinessReset      BusinessResetStore
	ResetSetupRequired bool
	// ListInterfaces is the adapter snapshot boundary; nil uses the platform enumerator.
	ListInterfaces func(context.Context) ([]platform.NetworkInterface, error)
	TrustedCore    *core.TrustedExecution

	Store          *state.Store
	Coordinator    *state.Coordinator
	Installer      CoreInstaller
	InstallRequest core.InstallRequest
	Supervisor     CoreSupervisor
	Controller     Controller
	BinaryExists   func() bool
	Subscriptions  *subscription.Service
	Preferences    *preferences.Service
	Settings       config.Settings
	RuntimeConfig  string
	StagingDir     string
	ValidateConfig func(context.Context, string) error
	RunScheduler   func(context.Context) error
	GeoIP          GeoIPService
	PrepareGeoIP   func(context.Context) (GeoIPCandidate, error)
	Onboarding     *onboarding.Service
	// Logging applies daemon-owned file logging settings at runtime.
	Logging LoggingRuntime
	// LoggingWait injects the observation interval wait for lifecycle tests.
	LoggingWait func(context.Context, time.Duration) error
	// RefreshLogSecrets replaces the exact subscription URL redaction snapshot.
	RefreshLogSecrets func(catalogURLs []string)
	Panels            PanelService
	// WebGateway is the optional loopback browser gateway. Failures do not stop the core supervisor.
	WebGateway WebGateway
	// WebOpenToken is the Web access credential used only to mint open-browser URLs for local clients.
	// It must never appear in status DTOs, logs, or default CLI output.
	WebOpenToken string
	// SysProxy is the OS system-proxy backend. Nil installs the platform default in New.
	SysProxy sysproxy.Backend
	// TunDetect is the TUN conflict detection backend. Nil installs the platform default in New.
	TunDetect tundetect.Backend
	// LookupTCPOccupant reports the PID listening on a host:port. Nil installs
	// platform.LookupTCPOccupant. Tests inject a fake to avoid real socket tables.
	LookupTCPOccupant func(string) (int, bool)
	// SettingsPath is where config.Save writes settings after system-proxy (and related) mutations.
	// Empty skips persistence (in-memory settings only).
	SettingsPath string
	// SaveSettings persists an independently prepared settings candidate.
	// Nil uses config.SaveWithCommit.
	SaveSettings func(string, config.Settings) (config.CommitResult, error)
	// DiagnosticReporter records internal diagnostics for actual operation execution.
	DiagnosticReporter diagnostics.Reporter
	// ServiceStatus reports the OS service registration state for onboarding review.
	// Optional; nil reports "unknown". Injected as a func (not *service.Manager) to keep
	// runtime free of the service package and break the main↔daemon assembly cycle.
	ServiceStatus func() (string, error)
	// InstallationStatus is a read-only app inspector; nil reports unknown.
	InstallationStatus func(context.Context) (protocol.InstallationStatus, error)
	// OnBackgroundError receives non-cancellation failures from the web gateway
	// and owned scheduler. Optional; nil keeps the previous discard behavior.
	OnBackgroundError func(component string, err error)
	// ValidationMode is the no-business install-validation daemon. It refuses
	// mutation, background refresh, and core start.
	ValidationMode bool
	// ActivationPhase is the durable install journal phase. Empty means no Unix
	// install journal (Windows / non-root private / already complete).
	ActivationPhase string
	// CoreRepairRequired keeps ordinary mutations and automatic starts blocked.
	CoreRepairRequired bool
}

// WebGateway is the loopback HTTP server for panel hosting and API proxying.
type WebGateway interface {
	Serve(context.Context) error
	SessionCount() int
	ListenAddr() string
}

type Manager struct {
	trafficHistory         *traffic.Service
	systemObservations     systemObservations
	authPreviewSourceCache authPreviewSourceCache
	previewSession         string
	previewSnapshots       overridePreviewCache
	recoveryOnly           bool
	authResetAllowed       bool
	businessReset          BusinessResetStore
	dataResetPending       atomic.Bool
	listInterfaces         func(context.Context) ([]platform.NetworkInterface, error)
	routingMessage         string // guarded by mutation ownership
	trustedCore            *core.TrustedExecution

	subscriptionRecoveryTimeout time.Duration
	subscriptionTimeout         time.Duration

	store                     *state.Store
	coordinator               *state.Coordinator
	installer                 CoreInstaller
	installRequest            core.InstallRequest
	supervisor                CoreSupervisor
	controller                Controller
	binaryExists              func() bool
	localCore                 atomic.Pointer[core.LocalCoreInfo]
	subscriptions             *subscription.Service
	preferences               *preferences.Service
	settings                  config.Settings
	runtimeConfig             string
	stagingDir                string
	validateConfig            func(context.Context, string) error
	runScheduler              func(context.Context) error
	geoip                     GeoIPService
	prepareGeoIP              func(context.Context) (GeoIPCandidate, error)
	onboarding                *onboarding.Service
	onboardingRestartRequired atomic.Bool
	logging                   LoggingRuntime
	loggingObservation        loggingObservation // guarded by mutation ownership
	egressTunName             string             // last confirmed own TUN, guarded by mutation ownership
	loggingUnsaved            bool               // remains set across observation failures until saved or restarted
	loggingWait               func(context.Context, time.Duration) error
	refreshLogSecrets         func(catalogURLs []string)
	panels                    PanelService
	webGateway                WebGateway
	webOpenToken              string
	sysProxy                  sysproxy.Backend
	tunDetect                 tundetect.Backend
	lookupOccupant            func(string) (int, bool)
	settingsPath              string
	saveSettings              func(string, config.Settings) (config.CommitResult, error)
	serviceStatus             func() (string, error)
	installationStatus        func(context.Context) (protocol.InstallationStatus, error)
	onBackgroundError         func(component string, err error)
	diagnosticReporter        diagnostics.Reporter
	validationMode            bool
	activationPhase           string
	settingsMu                sync.RWMutex
	configGeneration          uint64
	coreEpoch                 uint64 // guarded by mutation ownership; includes startup preparation
	tunLastError              string
	maintenance               chan struct{}
	subscriptionChanges       chan struct{}
	installed                 chan struct{}
	closing                   atomic.Bool
	mutationDegraded          atomic.Bool
	coreUpdate                atomic.Pointer[coreUpdateReservation]
	coreRecovery              atomic.Bool
	stopCoreOnUnlock          atomic.Bool
	running                   atomic.Bool
	coreRunRequested          atomic.Bool
	operationsMu              sync.Mutex
	operations                map[string]*operationEntry

	startupSystemProxyApplying atomic.Bool
	startupTunApplying         atomic.Bool
}

type operationEntry struct {
	done     chan struct{}
	result   any
	err      error
	warnings protocol.WarningOutcome
}

func New(options Options) *Manager {
	if options.ListInterfaces == nil {
		options.ListInterfaces = platform.NetworkInterfaces
	}
	store := options.Store
	if store == nil {
		store = state.NewStore(state.Snapshot{Health: "ok"})
	}
	coordinator := options.Coordinator
	if coordinator == nil {
		coordinator = state.NewCoordinator(store)
	}
	binaryExists := options.BinaryExists
	if binaryExists == nil {
		binaryExists = func() bool { return true }
	}
	sysProxy := options.SysProxy
	if sysProxy == nil {
		sysProxy = sysproxy.Platform()
	}
	tunDetect := options.TunDetect
	if tunDetect == nil {
		tunDetect = tundetect.Platform()
	}
	lookupOccupant := options.LookupTCPOccupant
	if lookupOccupant == nil {
		lookupOccupant = func(addr string) (int, bool) {
			occ, ok := platform.LookupTCPOccupant(addr)
			if !ok {
				return 0, false
			}
			return occ.PID, true
		}
	}
	saveSettings := options.SaveSettings
	if saveSettings == nil {
		saveSettings = config.SaveWithCommit
	}
	settings := options.Settings.Clone()
	if settings.Schema == "" {
		settings = config.Defaults()
	}
	manager := &Manager{
		previewSession: rand.Text(),
		recoveryOnly:   options.RecoveryOnly, authResetAllowed: options.AuthResetAllowed,
		businessReset:               options.BusinessReset,
		subscriptionRecoveryTimeout: subscriptionRecoveryTimeout,
		subscriptionTimeout:         subscriptionExecutionTimeout,
		trustedCore:                 options.TrustedCore,

		store:              store,
		coordinator:        coordinator,
		installer:          options.Installer,
		installRequest:     options.InstallRequest,
		supervisor:         options.Supervisor,
		controller:         options.Controller,
		binaryExists:       binaryExists,
		subscriptions:      options.Subscriptions,
		preferences:        options.Preferences,
		settings:           settings,
		runtimeConfig:      options.RuntimeConfig,
		stagingDir:         options.StagingDir,
		validateConfig:     options.ValidateConfig,
		runScheduler:       options.RunScheduler,
		geoip:              options.GeoIP,
		prepareGeoIP:       options.PrepareGeoIP,
		onboarding:         options.Onboarding,
		logging:            options.Logging,
		loggingWait:        options.LoggingWait,
		refreshLogSecrets:  options.RefreshLogSecrets,
		panels:             options.Panels,
		webGateway:         options.WebGateway,
		webOpenToken:       options.WebOpenToken,
		sysProxy:           sysProxy,
		tunDetect:          tunDetect,
		listInterfaces:     options.ListInterfaces,
		lookupOccupant:     lookupOccupant,
		settingsPath:       options.SettingsPath,
		saveSettings:       saveSettings,
		serviceStatus:      options.ServiceStatus,
		installationStatus: options.InstallationStatus,
		onBackgroundError:  options.OnBackgroundError,
		diagnosticReporter: options.DiagnosticReporter,
		validationMode:     options.ValidationMode,
		activationPhase:    options.ActivationPhase,
		maintenance:        make(chan struct{}, 1),
		installed:          make(chan struct{}, 1),
		operations:         make(map[string]*operationEntry),
	}
	manager.publishLocalCore(store.Load().Core.Version)
	manager.dataResetPending.Store(options.ResetSetupRequired)
	manager.subscriptionChanges = make(chan struct{}, 1)
	manager.maintenance <- struct{}{}
	if manager.subscriptions != nil {
		snapshot := manager.store.Load()
		manager.syncSubscriptionState(&snapshot, manager.subscriptions.Snapshot())
		manager.store.Store(snapshot)
	}
	if options.CoreRepairRequired {
		manager.publishLocalCore("")
		manager.coreRecovery.Store(true)
		snapshot := manager.store.Load()
		snapshot.Health, snapshot.LastError = "degraded", "Core update recovery required"
		snapshot.Core.Status, snapshot.Core.LastError = "degraded", "Core update recovery required"
		manager.store.Store(snapshot)
	}
	if options.TrafficPath != "" && !manager.validationMode && !manager.recoveryOnly {
		manager.trafficHistory = manager.newTrafficHistory(options.TrafficPath, options.ResolveTrafficProcesses)
	}
	return manager
}

func (m *Manager) Run(ctx context.Context) error {
	defer m.closeSystemObservations()
	defer m.closing.Store(true)
	defer m.startupSystemProxyApplying.Store(false)
	defer m.startupTunApplying.Store(false)
	if m.validationMode || m.recoveryOnly {
		<-ctx.Done()
		return nil
	}
	if !m.businessMutationAllowed() {
		return protocol.APIError{Code: protocol.CodeInvalidState, Message: "install activation is required"}
	}
	if closer, ok := m.geoip.(interface{ Close() error }); ok {
		defer func() {
			if err := closer.Close(); err != nil {
				m.reportWarning(ctx, "geoip", "cleanup.failed", err)
			}
		}()
	}
	if m.webGateway != nil {
		webDone := make(chan struct{})
		go func() {
			defer close(webDone)
			// Panel/gateway failure must not stop mihomo supervision.
			m.reportBackgroundContext(ctx, "web-gateway", m.webGateway.Serve(ctx))
		}()
		defer func() { <-webDone }()
	}
	if m.trafficHistory != nil {
		historyCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); m.trafficHistory.Run(historyCtx) }()
		defer func() { cancel(); <-done }()
	}
	if m.runScheduler != nil {
		schedulerCtx, cancelScheduler := context.WithCancel(ctx)
		schedulerDone := make(chan struct{})
		go func() {
			defer close(schedulerDone)
			m.reportBackgroundContext(schedulerCtx, "scheduler", m.runScheduler(schedulerCtx))
		}()
		defer func() {
			cancelScheduler()
			<-schedulerDone
		}()
	}
	if m.logging != nil && m.controller != nil {
		loggingCtx, cancelLogging := context.WithCancel(ctx)
		loggingDone := make(chan struct{})
		go func() { defer close(loggingDone); m.runLoggingObserver(loggingCtx) }()
		defer func() { cancelLogging(); <-loggingDone }()
	}
	shutdownObserved := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			m.closing.Store(true)
			m.closeSystemObservations()
		case <-shutdownObserved:
		}
	}()
	defer close(shutdownObserved)
	if m.supervisor == nil {
		m.setCoreState(state.CoreState{Status: "degraded", LastError: "mihomo supervisor is unavailable"})
		<-ctx.Done()
		return nil
	}
	m.coreRunRequested.Store(true)
	defer m.coreRunRequested.Store(false)
	missing := m.coreRecovery.Load() || !m.binaryExists() || m.dataResetPending.Load()
	initialCoreAvailable := !missing
	if paused, ok := m.supervisor.(interface{ WaitForCore() }); ok && missing {
		if !m.coreRecovery.Load() && !m.dataResetPending.Load() {
			m.setCoreState(state.CoreState{Status: "missing"})
		}
		paused.WaitForCore()
	} else {
		for missing {
			m.setCoreState(state.CoreState{Status: "missing"})
			select {
			case <-ctx.Done():
				return nil
			case <-m.installed:
			}
			missing = !m.binaryExists()
		}
	}
	m.running.Store(true)
	// Best-effort restore of desired OS system proxy; failures must not block core supervision.
	if !missing {
		apply := m.ApplyDesiredSystemProxy
		if initialCoreAvailable {
			apply = m.applyStartupSystemProxy
		}
		if err := apply(ctx); err != nil {
			m.reportWarning(ctx, "system-proxy", "restore.failed", err)
		}
	}
	defer func() {
		if err := m.ClearOwnedSystemProxy(context.Background()); err != nil {
			m.reportWarning(ctx, "system-proxy", "cleanup.failed", err)
		}
	}()
	if initialCoreAvailable && ctx.Err() == nil {
		m.startupTunApplying.Store(tunManaged(m.settingsSnapshot().Tun))
	}
	err := m.supervisor.Run(ctx)
	m.startupTunApplying.Store(false)
	m.running.Store(false)
	if ctx.Err() != nil {
		if err == nil || diagnostics.NormalCancellation(ctx, err) {
			return nil
		}
		return err
	}
	if err != nil {
		m.setCoreState(state.CoreState{Status: "degraded", LastError: "mihomo supervisor stopped"})
	}
	return err
}

func (m *Manager) reportBackground(component string, err error) {
	m.reportBackgroundContext(context.Background(), component, err)
}

func (m *Manager) reportWarning(ctx context.Context, component, event string, err error) {
	if err == nil || m.diagnosticReporter == nil || diagnostics.AlreadyReported(err) {
		return
	}
	level, emit := diagnostics.FailureLevel(ctx, err)
	if !emit {
		return
	}
	if level > slog.LevelWarn {
		level = slog.LevelWarn
	}
	m.diagnosticReporter(ctx, diagnostics.Record{Component: component, Event: event, Level: level, Err: err})
}

func (m *Manager) reportBackgroundContext(ctx context.Context, component string, err error) {
	if diagnostics.AlreadyReported(err) {
		return
	}
	level, emit := diagnostics.FailureLevel(ctx, err)
	if !emit {
		return
	}
	if m.diagnosticReporter != nil {
		m.diagnosticReporter(ctx, diagnostics.Record{Component: component, Event: "background.failed", Level: level, Err: err})
	} else if m.onBackgroundError != nil && !diagnostics.NormalCancellation(ctx, err) {
		m.onBackgroundError(component, err)
	}
}

func (m *Manager) Observe(observation supervisor.Observation) {
	switch observation.Status {
	case supervisor.StatusRunning, supervisor.StatusBackoff, supervisor.StatusDegraded, supervisor.StatusStopped:
		m.startupTunApplying.Store(false)
	}
	if m.lockMaintenance(context.Background()) != nil {
		return
	}
	defer m.unlock()
	current := m.store.Load().Core
	if current.Status != string(observation.Status) || current.PID != observation.PID || current.Restarts != observation.Restarts || !current.StartedAt.Equal(observation.StartedAt) {
		m.coreEpoch++
		m.invalidateSystemObservations()
		m.loggingObservation = loggingObservation{}
	}
	m.setCoreStateLocked(state.CoreState{
		Status:      string(observation.Status),
		PID:         observation.PID,
		Restarts:    observation.Restarts,
		LastError:   observation.LastError,
		NextRetryAt: observation.NextRetryAt,
		StartedAt:   observation.StartedAt,
		Version:     current.Version,
		Channel:     current.Channel,
		AlphaSHA:    current.AlphaSHA,
	})
}

func (m *Manager) Snapshot() state.Snapshot { return m.store.Load() }

// BrowserSessions returns the approximate concurrent authenticated Web gateway sessions.
func (m *Manager) BrowserSessions() int {
	if m.webGateway == nil {
		return 0
	}
	return m.webGateway.SessionCount()
}

// WebListenAddr returns the bound Web gateway address when available.
func (m *Manager) WebListenAddr() string {
	settings := m.settingsSnapshot()
	if m.webGateway == nil {
		return settings.WebAddr
	}
	if addr := m.webGateway.ListenAddr(); addr != "" {
		return addr
	}
	return settings.WebAddr
}

func (m *Manager) Proxies(ctx context.Context) (mihomo.Proxies, error) {
	if m.controller == nil {
		return mihomo.Proxies{}, protocol.APIError{Code: protocol.CodeInvalidState, Message: "mihomo controller is unavailable"}
	}
	return m.controller.Proxies(ctx)
}

func (m *Manager) DelayGroup(ctx context.Context, group, testURL string, timeoutMilliseconds int) (mihomo.Delays, error) {
	if m.controller == nil {
		return nil, protocol.APIError{Code: protocol.CodeInvalidState, Message: "mihomo controller is unavailable"}
	}
	return m.controller.DelayGroup(ctx, group, testURL, timeoutMilliseconds)
}

func (m *Manager) DelayProxy(ctx context.Context, name, testURL string, timeoutMilliseconds int) (uint16, error) {
	if m.controller == nil {
		return 0, protocol.APIError{Code: protocol.CodeInvalidState, Message: "mihomo controller is unavailable"}
	}
	global, err := m.controller.Proxies(ctx)
	if err != nil {
		return 0, fmt.Errorf("read global proxies for delay: %w", err)
	}
	if _, exists := global.Proxies[name]; exists {
		return m.controller.DelayProxy(ctx, name, testURL, timeoutMilliseconds)
	}
	providers, err := m.proxyProviders(ctx)
	if err != nil {
		return 0, err
	}
	_, _, sources := resolveProxyCatalog(global, providers)
	provider, found := sources[name]
	if !found {
		return 0, protocol.APIError{Code: protocol.CodeUpstreamFailure, Message: "Proxy node was not found"}
	}
	return m.controller.(proxyProviderController).DelayProviderProxy(ctx, provider, name, testURL, timeoutMilliseconds)
}

func (m *Manager) Connections(ctx context.Context) (mihomo.Connections, error) {
	if m.controller == nil {
		return mihomo.Connections{}, protocol.APIError{Code: protocol.CodeInvalidState, Message: "mihomo controller is unavailable"}
	}
	return m.controller.Connections(ctx)
}

func (m *Manager) Rules(ctx context.Context) (mihomo.Rules, error) {
	if m.controller == nil {
		return mihomo.Rules{}, protocol.APIError{Code: protocol.CodeInvalidState, Message: "mihomo controller is unavailable"}
	}
	return m.controller.Rules(ctx)
}

func (m *Manager) RuleProviders(ctx context.Context) (mihomo.RuleProviders, error) {
	if m.controller == nil {
		return mihomo.RuleProviders{}, protocol.APIError{Code: protocol.CodeInvalidState, Message: "mihomo controller is unavailable"}
	}
	return m.controller.RuleProviders(ctx)
}

func (m *Manager) UpdateRuleProvider(ctx context.Context, operation Operation, name string) error {
	return m.RefreshProvider(ctx, operation, name)
}

func (m *Manager) Stream(ctx context.Context, kind mihomo.StreamKind, receive func(json.RawMessage) error) error {
	if m.controller == nil {
		return protocol.APIError{Code: protocol.CodeInvalidState, Message: "mihomo controller is unavailable"}
	}
	return m.controller.Stream(ctx, kind, receive)
}

func (m *Manager) Install(ctx context.Context, operation Operation) (core.InstallResult, error) {
	result, err := m.doOperation(ctx, "install:"+operation.ID, func(ctx context.Context) (any, error) {
		if operation.ExecutionMode == protocol.ExecutionModeSetup {
			if err := m.checkIfRevision(operation.IfRevision); err != nil {
				return nil, err
			}
		}
		if m.installer == nil {
			return nil, protocol.APIError{Code: protocol.CodeInvalidState, Message: "core installer is unavailable"}
		}
		targetSettings := m.settingsSnapshot()

		inputs, err := m.captureCoreUpdateInputsForOperation(ctx, operation)
		if err != nil {
			return nil, err
		}

		channel := inputs.selection.Channel
		if operation.ExecutionMode == protocol.ExecutionModeSetup {
			channel = targetSettings.CoreChannel
			inputs.selection.Bundle = targetSettings.CoreChannelBundle
		}
		if channel == "" {
			channel = "stable"
		}
		if operation.Channel != nil {
			channel = *operation.Channel
		}
		if channel != "stable" && channel != "alpha" {
			return nil, protocol.APIError{Code: protocol.CodeDataFailure, Message: "invalid core channel"}
		}
		installRequest := m.installRequest
		installRequest.CurrentVersion = m.store.Load().Core.Version
		installRequest.Channel = channel
		installRequest.AlphaSHA = m.store.Load().Core.AlphaSHA
		// Setup may reuse a matching local core after validating current generated inputs.
		// Legacy source-only requests retain their existing version-probe behavior.
		if operation.ExecutionMode == protocol.ExecutionModeSetup {
			result, reused, err := m.reuseSetupCore(ctx, operation, channel, inputs.selection.Bundle)
			if err != nil {
				return nil, err
			}
			if reused {
				return result, nil
			}
		}
		if operation.Source == "setup" && operation.ExecutionMode == "" {
			observed := m.localCore.Load()
			if version, detectErr := m.installer.DetectVersion(ctx, installRequest.BinaryPath); detectErr == nil && version != "" {
				err := func() error {
					if err := m.lockSetupMutation(ctx, operation); err != nil {
						return err
					}
					defer m.unlock()
					if observed != m.localCore.Load() {
						return protocol.APIError{Code: protocol.CodeRevisionConflict, Message: "local core changed during version detection"}
					}
					if err := ctx.Err(); err != nil {
						return err
					}
					if err := m.checkIfRevision(operation.IfRevision); err != nil {
						return err
					}

					sidecar := filepath.Join(filepath.Dir(installRequest.BinaryPath), "core-channel")
					candidate, err := m.prepareSettings(func(settings *config.Settings) error {
						_, applyErr := config.ApplyCoreChannelSidecar(settings, sidecar)
						return applyErr
					})
					if err != nil {
						return err
					}
					if err := ctx.Err(); err != nil {
						return err
					}
					if !candidate.changed {
						m.publishLocalCore(version)
						return nil
					}
					if _, err := m.saveSettingsCandidate(ctx, candidate); err != nil {
						return err
					}
					m.publishSettings(candidate)
					_, err = m.updateStateLocked(context.WithoutCancel(ctx), state.CommandMeta{
						ID: operation.ID, Source: operation.Source, IfRevision: operation.IfRevision,
					}, func(snapshot state.Snapshot) (state.Snapshot, error) {
						snapshot.Core.Version = version
						snapshot.Core.Channel = candidate.after.CoreChannel
						return snapshot, nil
					})
					if err == nil {
						m.publishLocalCore(version)
					}
					return err
				}()
				if err != nil {
					return nil, err
				}
				return core.InstallResult{Version: version, Updated: false}, nil
			}
			// -v 失败（缺失/损坏）→ 落 Prepare 联网修复（失败由 Prepare 报错并提示 aio 脚本）。
		}
		candidate, err := m.installer.Prepare(ctx, installRequest)
		if err != nil {
			return nil, err
		}
		defer candidate.Cleanup()
		if prepared, ok := candidate.(interface{ Warnings() []error }); ok {
			for _, warning := range prepared.Warnings() {
				collectWarning(ctx, "core", "prepare.warning", warning)
			}
		}
		attempt := 0
		revalidate := func() error {
			currentAttempt := attempt
			attempt++
			if operation.ExecutionMode == protocol.ExecutionModeSetup && currentAttempt > 0 && (inputs.generation != m.currentConfigGeneration() || inputs.configuration != m.coreConfigIdentity()) {
				generation, identity, err := m.revalidateSetupCore(ctx, candidate)
				if err != nil {
					return err
				}
				inputs.generation, inputs.configuration = generation, identity
			}
			return nil
		}
		if prepared, ok := candidate.(interface{ UpdateCandidate() core.PreparedUpdate }); ok && prepared.UpdateCandidate() != nil {
			return retrySetupPreparation(ctx, operation, func() (any, error) {
				if err := revalidate(); err != nil {
					return nil, err
				}
				return m.installCoreUpdate(ctx, operation, inputs, candidate, prepared.UpdateCandidate(), channel, false)
			})
		}
		var result core.InstallResult
		commitWork := func() error {
			if err := m.lockSetupMutation(ctx, operation); err != nil {
				return err
			}
			defer m.unlock()
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := m.checkIfRevision(operation.IfRevision); err != nil {
				return err
			}

			if operation.ExecutionMode == protocol.ExecutionModeSetup && (inputs.generation != m.currentConfigGeneration() || inputs.configuration != m.coreConfigIdentity()) {
				return setupPreparationChanged{resource: "Core configuration"}
			}

			candidateUpdated := candidate.Updated()
			result, err = candidate.Commit()
			if err != nil {
				return err
			}
			m.publishLocalCore(result.Version)
			if candidateUpdated {
				applyCommittedIdentity := func(snapshot state.Snapshot) state.Snapshot {
					snapshot.Core.Version = result.Version
					snapshot.Core.Channel = channel
					snapshot.Core.AlphaSHA = result.AlphaSHA
					if channel == "stable" {
						snapshot.Core.AlphaSHA = ""
					}
					return snapshot
				}
				if _, err := m.updateSettings(ctx, func(settings *config.Settings) error {
					settings.CoreChannel = channel
					if operation.ExecutionMode == protocol.ExecutionModeSetup {
						settings.CoreChannelBundle = inputs.selection.Bundle
					}
					return nil
				}); err != nil {
					_, settlementErr := m.updateStateLocked(context.WithoutCancel(ctx), state.CommandMeta{
						ID: operation.ID, Source: operation.Source,
					}, func(snapshot state.Snapshot) (state.Snapshot, error) {
						snapshot = applyCommittedIdentity(snapshot)
						degradedErr := m.enterMutationDegraded(&snapshot)
						return snapshot, degradedErr
					})
					return settlementErr
				}
				_, err = m.updateStateLocked(context.WithoutCancel(ctx), state.CommandMeta{
					ID: operation.ID, Source: operation.Source,
				}, func(snapshot state.Snapshot) (state.Snapshot, error) {
					return applyCommittedIdentity(snapshot), nil
				})
			}
			return err
		}
		_, err = retrySetupPreparation(ctx, operation, func() (any, error) {
			if err := revalidate(); err != nil {
				return nil, err
			}

			if m.trustedCore != nil {
				maintenance, ok := m.supervisor.(interface {
					Maintain(context.Context, func() error) error
				})
				if !ok {
					return nil, protocol.APIError{Code: protocol.CodeInvalidState, Message: "trusted core maintenance unavailable"}
				}
				err = maintenance.Maintain(ctx, commitWork)
			} else {
				err = commitWork()
			}
			return nil, err
		})
		if err != nil {
			return nil, err
		}
		if !result.Updated {
			return result, nil
		}
		if m.running.Load() && m.trustedCore == nil {
			if err := m.supervisor.Restart(ctx); err != nil {
				return nil, err
			}
		} else {
			select {
			case m.installed <- struct{}{}:
			default:
			}
		}
		return result, nil
	})
	if err != nil {
		return core.InstallResult{}, err
	}
	return result.(core.InstallResult), nil
}

// ServiceStatus reports the OS service registration state for onboarding review.
// Advisory: a nil injector or any error resolves to "unknown" and never fails, so the
// endpoint stays 200 and onboarding is never blocked (design §5.3, §8).
func (m *Manager) ServiceStatus(ctx context.Context) (protocol.ServiceStatus, error) {
	unknown := protocol.ServiceStatus{Schema: "mihari/v1", Status: "unknown"}
	if m.serviceStatus == nil {
		return unknown, nil
	}
	for {
		key := m.observationKey("")
		status, err := m.systemObservations.service.Get(ctx, key, time.Duration(key.policy.ObservationReuseSeconds)*time.Second, func(context.Context) (string, error) {
			value, err := m.serviceStatus()
			if err == nil && value == "" {
				err = errors.New("service observation unavailable")
			}
			return value, err
		})
		if errors.Is(err, observation.ErrInvalidated) && ctx.Err() == nil {
			continue
		}
		if err != nil {
			return unknown, nil
		}
		if key != m.observationKey("") {
			if ctx.Err() != nil {
				return unknown, nil
			}
			continue
		}
		return protocol.ServiceStatus{Schema: "mihari/v1", Status: status}, nil
	}
}

func (m *Manager) Restart(ctx context.Context, operation Operation) error {
	_, err := m.doOperation(ctx, "restart:"+operation.ID, func(ctx context.Context) (any, error) {
		if m.supervisor == nil {
			return nil, protocol.APIError{Code: protocol.CodeInvalidState, Message: "mihomo is not running"}
		}
		if err := m.lockMutation(ctx); err != nil {
			return nil, err
		}
		m.unlock()
		if err := m.supervisor.Restart(ctx); err != nil {
			return nil, err
		}
		return struct{}{}, nil
	})
	return err
}

func (m *Manager) SelectProxy(ctx context.Context, operation Operation, group, name string) error {
	_, err := m.doOperation(ctx, "select:"+operation.ID, func(ctx context.Context) (any, error) {
		if group == "GLOBAL" {
			if name == "" {
				return nil, routingArgument("GLOBAL selection is empty")
			}
			if err := m.lockMutation(ctx); err != nil {
				return nil, err
			}
			defer m.unlock()
			if err := m.checkIfRevision(operation.IfRevision); err != nil {
				return nil, err
			}
			_, changed, err := m.changeRoutingLocked(ctx, m.settingsSnapshot().RoutingMode(), name, false, m.routingCoreStopped())
			if err != nil {
				m.markRoutingDegraded(ctx, err)
			}
			if err == nil && changed {
				_, err = m.updateStateLocked(context.WithoutCancel(ctx), state.CommandMeta{ID: operation.ID, Source: operation.Source}, func(s state.Snapshot) (state.Snapshot, error) { return s, nil })
			}
			return nil, err
		}
		if m.controller == nil {
			return nil, protocol.APIError{Code: protocol.CodeInvalidState, Message: "mihomo controller is unavailable"}
		}
		if err := m.withControllerMutation(ctx, operation, func() error { return m.controller.SelectProxy(ctx, group, name) }); err != nil {
			return nil, err
		}
		return struct{}{}, nil
	})
	return err
}

func (m *Manager) CloseConnection(ctx context.Context, operation Operation, id string) error {
	_, err := m.doOperation(ctx, "close:"+operation.ID, func(ctx context.Context) (any, error) {
		if m.controller == nil {
			return nil, protocol.APIError{Code: protocol.CodeInvalidState, Message: "mihomo controller is unavailable"}
		}
		if err := m.withControllerMutation(ctx, operation, func() error { return m.controller.CloseConnection(ctx, id) }); err != nil {
			return nil, err
		}
		return struct{}{}, nil
	})
	return err
}

func (m *Manager) CloseAllConnections(ctx context.Context, operation Operation) error {
	_, err := m.doOperation(ctx, "close-all:"+operation.ID, func(ctx context.Context) (any, error) {
		if m.controller == nil {
			return nil, protocol.APIError{Code: protocol.CodeInvalidState, Message: "mihomo controller is unavailable"}
		}
		if err := m.withControllerMutation(ctx, operation, func() error { return m.controller.CloseAllConnections(ctx) }); err != nil {
			return nil, err
		}
		return struct{}{}, nil
	})
	return err
}

func (m *Manager) withControllerMutation(ctx context.Context, operation Operation, mutation func() error) error {
	return m.withMaintenance(ctx, func() error {
		if operation.IfRevision != nil {
			current := m.store.Load().Revision
			if *operation.IfRevision != current {
				return protocol.APIError{
					Code:    protocol.CodeRevisionConflict,
					Message: "state revision changed",
					Details: map[string]any{
						"expected_revision": *operation.IfRevision,
						"current_revision":  current,
					},
				}
			}
		}
		if err := mutation(); err != nil {
			return err
		}
		_, err := m.updateStateLocked(context.WithoutCancel(ctx), state.CommandMeta{
			ID:     operation.ID,
			Source: operation.Source,
		}, func(snapshot state.Snapshot) (state.Snapshot, error) {
			return snapshot, nil
		})
		return err
	})
}

func (m *Manager) withMaintenance(ctx context.Context, operation func() error) error {
	if err := m.lockMutation(ctx); err != nil {
		return err
	}
	defer m.unlock()
	if err := m.checkOpen(); err != nil {
		return err
	}
	return operation()
}

func (m *Manager) unlock() {
	stop := m.stopCoreOnUnlock.Swap(false)
	m.releaseMutation()
	if stop {
		if maintenance, ok := m.supervisor.(interface {
			Maintain(context.Context, func() error) error
		}); ok {
			err := maintenance.Maintain(context.Background(), func() error {
				return protocol.APIError{Code: protocol.CodeDataFailure, Message: "configuration recovery required", Details: map[string]any{"degraded": true}}
			})
			m.reportBackground("core-recovery", err)
		}
	}
}

func (m *Manager) checkOpen() error {
	if m.closing.Load() {
		return protocol.APIError{Code: protocol.CodeInvalidState, Message: "mihari daemon is shutting down"}
	}
	return nil
}

func (m *Manager) doOperation(ctx context.Context, key string, execute func(context.Context) (any, error)) (any, error) {
	if m.ownsCoreUpdate(ctx) {
		// Internal startup/health work belongs to the enclosing update owner;
		// retain its warning batch and report a final failure only once.
		return execute(ctx)
	}
	if err := m.checkOpen(); err != nil {
		return nil, err
	}
	executeOnce := func() (any, protocol.WarningOutcome, error) {
		executionCtx, batch := newOperationDiagnostics(ctx, key)
		var result any
		var err error
		if m.recoveryOnly && !strings.HasPrefix(key, "data-reset:") && !strings.HasPrefix(key, "proxy-auth:") {
			err = protocol.APIError{Code: protocol.CodeInvalidState, Message: "startup recovery only permits data or proxy-auth reset; restart the daemon after recovery"}
		} else if m.coreRecovery.Load() && !strings.HasPrefix(key, "reinstall:") {
			err = protocol.APIError{Code: protocol.CodeInvalidState, Message: "core reinstall required"}
		} else {
			result, err = execute(executionCtx)
		}
		warnings := m.flushDiagnostics(executionCtx, batch)
		if err != nil && !diagnostics.AlreadyReported(err) {
			if level, emit := diagnostics.FailureLevel(executionCtx, err); emit {
				err = diagnostics.ReportError(executionCtx, m.diagnosticReporter, diagnostics.Record{
					Component: "runtime",
					Event:     "operation.failed",
					Level:     level,
					Err:       err,
				})
				if m.diagnosticReporter != nil {
					err = diagnostics.MarkReported(err)
				}
			}
		}
		if err == nil && m.diagnosticReporter != nil && operationSuccessKey(key) {
			m.diagnosticReporter(executionCtx, diagnostics.Record{
				Component: "runtime",
				Event:     "operation.succeeded",
				Level:     slog.LevelInfo,
			})
		}
		return result, warnings, err
	}
	returnResult := func(result any, warnings protocol.WarningOutcome, err error) (any, error) {
		diagnostics.ReturnWarnings(ctx, warnings)
		return result, err
	}
	if key == "" || key[len(key)-1] == ':' {
		return returnResult(executeOnce())
	}
	m.operationsMu.Lock()
	if existing := m.operations[key]; existing != nil {
		m.operationsMu.Unlock()
		select {
		case <-existing.done:
			return returnResult(existing.result, existing.warnings, existing.err)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	entry := &operationEntry{done: make(chan struct{})}
	if len(m.operations) >= 256 {
		for operationKey, operation := range m.operations {
			select {
			case <-operation.done:
				delete(m.operations, operationKey)
			default:
			}
			if len(m.operations) < 256 {
				break
			}
		}
		if len(m.operations) >= 256 {
			m.operationsMu.Unlock()
			return returnResult(executeOnce())
		}
	}
	m.operations[key] = entry
	m.operationsMu.Unlock()

	result, warnings, err := executeOnce()
	entry.result, entry.err, entry.warnings = result, err, warnings.References()
	close(entry.done)
	return returnResult(result, warnings, err)
}

func (m *Manager) setCoreState(coreState state.CoreState) {
	if m.lockMaintenance(context.Background()) != nil {
		return
	}
	defer m.unlock()
	m.setCoreStateLocked(coreState)
}

func (m *Manager) setCoreStateLocked(coreState state.CoreState) {
	_, _ = m.updateStateLocked(context.Background(), state.CommandMeta{Source: "runtime"}, func(snapshot state.Snapshot) (state.Snapshot, error) {
		snapshot.Core = coreState
		return snapshot, nil
	})
}
