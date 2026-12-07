package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/mihari-proxy/mihari/internal/config"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/core"
	"github.com/mihari-proxy/mihari/internal/diagnostics"
	"github.com/mihari-proxy/mihari/internal/geoip"
	"github.com/mihari-proxy/mihari/internal/logging"
	"github.com/mihari-proxy/mihari/internal/mihomo"
	"github.com/mihari-proxy/mihari/internal/onboarding"
	"github.com/mihari-proxy/mihari/internal/panel"
	"github.com/mihari-proxy/mihari/internal/panel/metacubexd"
	"github.com/mihari-proxy/mihari/internal/panel/zashboard"
	"github.com/mihari-proxy/mihari/internal/platform"
	"github.com/mihari-proxy/mihari/internal/preferences"
	runtimeapi "github.com/mihari-proxy/mihari/internal/runtime"
	"github.com/mihari-proxy/mihari/internal/state"
	"github.com/mihari-proxy/mihari/internal/subscription"
	"github.com/mihari-proxy/mihari/internal/supervisor"
	"github.com/mihari-proxy/mihari/internal/sysproxy"
	"github.com/mihari-proxy/mihari/internal/tundetect"
	"github.com/mihari-proxy/mihari/internal/web"
)

type RuntimeAssembly struct {
	StartupCleanup func(context.Context) error
	SetupRequired  bool
	Manager        *runtimeapi.Manager
	Store          *state.Store
	Web            *web.Server
	mihomoStarter  supervisor.CommandStarter
}

type RuntimeBuildOptions struct {
	// ResetStore injects the daemon-owned reset boundary; nil uses fixed managed files.
	ResetStore runtimeapi.BusinessResetStore
	// SysProxy is injectable so integration tests never touch the workstation proxy.
	SysProxy    sysproxy.Backend
	TrustedCore *core.TrustedExecution
	Resources   StartupResources
	// PortProbeListen opens temporary TCP listeners only for the managed-port probe.
	// Nil uses net.Listen; it does not replace controller or gateway listeners.
	PortProbeListen func(network, address string) (net.Listener, error)

	InitialSetupRequired bool
	SettingsPath         string
	ServiceStatus        func() (string, error)
	InstallationInspect  func(context.Context) (InstallationStatus, error)
	Logging              runtimeapi.LoggingRuntime
	DiagnosticReporter   diagnostics.Reporter
	RefreshLogSecrets    func(catalogURLs []string)
	MihomoStdout         io.Writer
	MihomoStderr         io.Writer
	SaveOnboardingState  func(string, onboarding.State) (config.CommitResult, error)
	OnBackgroundError    func(component string, err error)
	ValidationMode       bool
	ValidationCore       core.ProvenanceStore
	ActivationPhase      string
	// ShareProcessGroup is enabled only by the installed launchd service assembly.
	ShareProcessGroup bool
}

// StartupResources settles historical resource journals before business stores load.
type StartupResources interface{ Recover(context.Context) error }

func BuildRuntime(paths platform.Paths, settings config.Settings, daemonVersion string, stdout, stderr io.Writer) (*RuntimeAssembly, error) {
	return BuildRuntimeWithOptions(paths, settings, daemonVersion, stdout, stderr, RuntimeBuildOptions{SettingsPath: paths.Settings})
}

func BuildRuntimeWithOptions(paths platform.Paths, settings config.Settings, daemonVersion string, stdout, stderr io.Writer, options RuntimeBuildOptions) (*RuntimeAssembly, error) {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if options.ValidationMode {
		return buildValidationRuntime(paths, settings, daemonVersion, options)
	}
	if options.ActivationPhase != "" && options.ActivationPhase != InstallPhaseActivationCommitted && options.ActivationPhase != InstallPhaseComplete {
		return nil, protocol.APIError{Code: protocol.CodeInvalidState, Message: "install activation is required"}
	}
	if options.TrustedCore != nil {
		if err := options.TrustedCore.CheckPaths(paths.Root, paths.CoreBinary, paths.RuntimeConfig); err != nil {
			return nil, err
		}
	}
	if err := paths.EnsureDirs(); err != nil {
		return nil, err
	}
	// Recover before opening catalog/onboarding or constructing any settings
	// consumer. The caller may have loaded settings before this recovery.
	if options.Resources != nil {
		if recovery, ok := options.Resources.(interface {
			RecoverState(context.Context) (*config.Settings, error)
		}); ok {
			recovered, err := recovery.RecoverState(context.Background())
			if err != nil {
				return nil, err
			}
			if recovered != nil {
				settings = recovered.Clone()
			}
		} else if err := options.Resources.Recover(context.Background()); err != nil {
			return nil, err
		}
	}
	resetOwner := BusinessReset{Paths: paths, Reporter: options.DiagnosticReporter}
	if err := resetOwner.Resume(context.Background()); err != nil {
		return nil, err
	}
	resetPending, err := resetOwner.Pending()
	if err != nil {
		return nil, err
	}
	if resetPending {
		settings, err = config.Load(paths.Settings)
		if err != nil {
			return nil, err
		}
	}
	subscriptions, err := subscription.Open(subscription.ServiceOptions{
		CatalogPath: paths.SubscriptionCatalog,
		CacheDir:    paths.SubscriptionCache,
		ProxyAddr:   platform.TCPDialAddress(settings.MixedAddr),
		Reporter:    options.DiagnosticReporter,
	})
	if err != nil {
		return nil, err
	}
	installer := core.Installer{Reporter: options.DiagnosticReporter}
	coreRepairRequired := false
	var coreRepairCause error
	if options.TrustedCore != nil {
		options.TrustedCore.SetDiagnosticReporter(options.DiagnosticReporter)

		if err := core.RecoverProvenance(context.Background(), options.TrustedCore.Provenance()); err != nil {
			return nil, err
		}
		coreRepairRequired, err = core.InterruptedUpdate(context.Background(), options.TrustedCore.Provenance())
		if err != nil {
			return nil, err
		}
		if coreRepairRequired {
			if err := options.TrustedCore.BindRepairConfig(context.Background()); err != nil {
				return nil, err
			}
		} else {
			content, err := startupConfig(subscriptions, settings)
			if err != nil {
				return nil, err
			}
			if err := options.TrustedCore.InitializeConfig(context.Background(), content); err != nil {
				// Keep the authenticated repair owner available when a local core
				// cannot validate startup. Binding still enforces the existing
				// protected configuration identity and never executes the core.
				if bindErr := options.TrustedCore.BindRepairConfig(context.Background()); bindErr != nil {
					return nil, errors.Join(err, bindErr)
				}
				coreRepairRequired, coreRepairCause = true, err
			}
		}
		installer = options.TrustedCore.Installer()
	} else {
		installer.Updates, err = core.NewUpdateStore(paths.Root)
		if err != nil {
			return nil, err
		}
		coreRepairRequired, err = core.InterruptedUpdate(context.Background(), installer.Updates)
		if err != nil {
			return nil, err
		}
		if !coreRepairRequired {
			// Endpoint edits persist settings for the next daemon lifetime. Bring
			// the retained runtime YAML up to date before constructing clients or
			// starting the core; a rejected candidate leaves the old file intact.
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			err := core.ReconcileRuntimeEndpoints(ctx, core.OSCommandRunner{}, paths.CoreBinary, paths.Root, paths.RuntimeConfig, settings, options.DiagnosticReporter)
			cancel()
			if err != nil {
				return nil, err
			}
		}
	}
	if coreRepairRequired && options.DiagnosticReporter != nil {
		options.DiagnosticReporter(context.Background(), diagnostics.Record{
			Component: "core", Event: "repair.required", Level: slog.LevelError,
			Err: errors.Join(coreRepairCause, fmt.Errorf("mihomo startup requires repair; automatic core start is blocked; retained update records and backups, when present: %s; use mihari core reinstall or System > Reinstall core to download the original channel's latest official core", filepath.Join(paths.Root, "staging", "core"))),
		})
	}
	if err := probeManagedPortsWithListener(settings, nil, options.PortProbeListen); err != nil {
		return nil, err
	}

	store := state.NewStore(state.Snapshot{
		Version:   daemonVersion,
		StartedAt: time.Now().UTC(),
		Health:    "ok",
	})
	if info, err := os.Stat(paths.CoreBinary); !coreRepairRequired && err == nil && !info.IsDir() {
		probeCtx, cancelProbe := context.WithTimeout(context.Background(), 5*time.Second)
		version, probeErr := installer.DetectVersion(probeCtx, paths.CoreBinary)
		cancelProbe()
		if probeErr == nil && version != "" {
			snapshot := store.Load()
			snapshot.Core = state.CoreState{Status: "stopped", Version: version, Channel: settings.CoreChannel}
			store.Store(snapshot)
		} else if probeErr != nil && options.DiagnosticReporter != nil {
			options.DiagnosticReporter(context.Background(), diagnostics.Record{
				Component: "core", Event: "version.observe.failed", Level: slog.LevelError, Err: probeErr,
			})
		}
	}
	coordinator := state.NewCoordinator(store)
	controller := mihomo.NewClient("http://"+settings.ControllerAddr, settings.ControllerSecret, nil)
	controller.SetDiagnosticReporter(options.DiagnosticReporter)
	// A persisted active subscription already had its generated config installed
	// into the runtime config file; without this the status API would report
	// "Not applied" after every daemon restart until the next subscription op.
	if catalog := subscriptions.Snapshot(); catalog.ActiveID != "" {
		if index := catalog.Index(catalog.ActiveID); index >= 0 && catalog.Profiles[index].Generation > 0 {
			snapshot := store.Load()
			snapshot.Config = state.ConfigState{Status: "ok", DesiredRevision: snapshot.Revision + 1, ObservedRevision: snapshot.Revision + 1}
			store.Store(snapshot)
		}
	}
	tuiPreferences, err := preferences.Open(paths.TUIPreferences)
	if err != nil {
		return nil, err
	}
	geoIPService := geoip.New(geoip.ServiceOptions{
		CountryPath: paths.GeoIPCountry,
		ASNPath:     paths.GeoIPASN,
		Reporter:    options.DiagnosticReporter,
		Downloader:  geoip.Downloader{StagingDir: paths.GeoIPStaging, Reporter: options.DiagnosticReporter},
	})
	settingsPath := options.SettingsPath
	if settingsPath == "" {
		settingsPath = paths.Settings
	}
	var onboardingWarning func(error)
	if options.OnBackgroundError != nil {
		onboardingWarning = func(err error) { options.OnBackgroundError("onboarding", err) }
	}
	onboardingService, err := onboarding.Open(onboarding.Options{
		StatePath:            paths.Onboarding,
		InitialSetupRequired: options.InitialSetupRequired,
		OfferTrafficChoice:   options.InitialSetupRequired,
		SaveState:            options.SaveOnboardingState,
		OnPersistenceWarning: onboardingWarning,
	})
	if err != nil {
		return nil, err
	}
	webCredential, err := panel.LoadOrCreateCredential(paths.WebCredential)
	if err != nil {
		return nil, err
	}
	zashboardAdapter := zashboard.New(nil, "")
	zashboardAdapter.Client.Reporter = options.DiagnosticReporter
	metacubexdAdapter := metacubexd.New(nil, "")
	metacubexdAdapter.Client.Reporter = options.DiagnosticReporter
	panelService, err := panel.Open(panel.ServiceOptions{
		WebRoot: paths.WebRoot, WebActive: paths.WebActive, StagingDir: paths.PanelStaging,
		Reporter: options.DiagnosticReporter,
		Adapters: []panel.Adapter{
			zashboardAdapter,
			metacubexdAdapter,
		},
	})
	if err != nil {
		return nil, err
	}
	webGateway, err := web.New(web.Options{
		Addr: settings.WebAddr,
		Auth: web.Authenticator{
			WebCredential:    webCredential,
			ControllerSecret: settings.ControllerSecret,
		},
		ControllerURL:    "http://" + settings.ControllerAddr,
		ControllerSecret: settings.ControllerSecret,
		Panel:            panelService,
		Reporter:         options.DiagnosticReporter,
	})
	if err != nil {
		return nil, err
	}
	starterStdout, starterStderr := stdout, stderr
	if options.MihomoStdout != nil {
		starterStdout = options.MihomoStdout
	}
	if options.MihomoStderr != nil {
		starterStderr = options.MihomoStderr
	}
	if starterStdout == nil {
		starterStdout = io.Discard
	}
	if starterStderr == nil {
		starterStderr = io.Discard
	}
	mihomoStarter := supervisor.CommandStarter{
		ShareProcessGroup: options.ShareProcessGroup,
		BinaryPath:        paths.CoreBinary,
		DataDir:           paths.Root,
		ConfigPath:        paths.RuntimeConfig,
		Stdout:            starterStdout,
		Stderr:            starterStderr,
	}
	if options.TrustedCore != nil {
		mihomoStarter.CommandFactory = options.TrustedCore.RunCommand
	}
	var manager *runtimeapi.Manager
	coreSupervisor := supervisor.New(supervisor.Options{
		Starter: mihomoStarter,
		BeforeStart: func(ctx context.Context) (func(), error) {
			return manager.PrepareCoreStart(ctx)
		},
		DiagnosticReporter: options.DiagnosticReporter,
		Health: func(ctx context.Context) error {
			_, err := controller.Version(ctx)
			if err == nil && manager != nil {
				err = manager.RestoreRouting(ctx)
			}
			return err
		},
		Observe: func(observation supervisor.Observation) {
			if manager != nil {
				manager.Observe(observation)
			}
		},
	})
	managerResetStore := options.ResetStore
	if managerResetStore == nil {
		managerResetStore = resetOwner
	}
	manager = runtimeapi.New(runtimeapi.Options{
		TrafficPath:        paths.TrafficHistory,
		BusinessReset:      managerResetStore,
		ResetSetupRequired: resetPending,
		ActivationPhase:    options.ActivationPhase,
		CoreRepairRequired: coreRepairRequired,
		Store:              store,
		Coordinator:        coordinator,
		Installer:          installer,
		TrustedCore:        options.TrustedCore,
		InstallRequest: core.InstallRequest{
			BinaryPath: paths.CoreBinary,
			DataDir:    paths.Root,
			ConfigPath: paths.RuntimeConfig,
			StagingDir: paths.Staging,
		},
		Supervisor:    coreSupervisor,
		Controller:    controller,
		Subscriptions: subscriptions,
		Preferences:   tuiPreferences,
		GeoIP:         geoIPService,
		PrepareGeoIP: func(ctx context.Context) (runtimeapi.GeoIPCandidate, error) {
			return geoIPService.PrepareUpdate(ctx)
		},
		Onboarding:         onboardingService,
		Logging:            options.Logging,
		DiagnosticReporter: options.DiagnosticReporter,
		RefreshLogSecrets:  options.RefreshLogSecrets,
		Panels:             panelService,
		WebGateway:         webGateway,
		WebOpenToken:       webCredential,
		Settings:           settings,
		SettingsPath:       settingsPath,
		ServiceStatus:      options.ServiceStatus,
		InstallationStatus: installationStatusReader(options.InstallationInspect),
		OnBackgroundError:  options.OnBackgroundError,
		SysProxy:           options.SysProxy,
		TunDetect:          tundetect.Platform(),
		RuntimeConfig:      paths.RuntimeConfig,
		StagingDir:         paths.SubscriptionStaging,
		ValidateConfig: func(ctx context.Context, candidatePath string) error {
			if options.TrustedCore != nil {
				return protocol.APIError{Code: protocol.CodeInvalidState, Message: "root config requires a generated capability"}
			}
			return core.ValidateConfig(ctx, core.OSCommandRunner{}, paths.CoreBinary, paths.Root, candidatePath)
		},
		RunScheduler: func(ctx context.Context) error {
			subScheduler := subscription.NewScheduler(subscription.SchedulerOptions{
				Snapshot: subscriptions.Snapshot,
				Changes:  manager.SubscriptionChanges(),
				Refresh:  schedulerSubscriptionRefresh(manager.RefreshSubscription, time.Now),
			})
			geoScheduler := geoip.Scheduler{
				NeedsUpdate: geoIPService.NeedsUpdate,
				Refresh:     schedulerGeoIPRefresh(manager.UpdateGeoIP, time.Now),
			}
			return runSchedulers(ctx, subScheduler.Run, geoScheduler.Run, options.DiagnosticReporter, options.OnBackgroundError)
		},
		BinaryExists: func() bool {
			if options.TrustedCore != nil {
				ready, err := options.TrustedCore.InstalledAvailable(context.Background())
				return err == nil && ready
			}
			info, err := os.Stat(paths.CoreBinary)
			return err == nil && !info.IsDir()
		},
	})
	webGateway.Mutator = webMutator{manager: manager, reporter: options.DiagnosticReporter}
	return &RuntimeAssembly{Manager: manager, Store: store, Web: webGateway, mihomoStarter: mihomoStarter,
		StartupCleanup: func(ctx context.Context) error {
			store := installer.UpdateStore()
			cleanupErr := core.CleanupCompletedUpdates(ctx, store)
			if cleanupErr != nil {
				return fmt.Errorf("cleanup core updates in %s: %w", filepath.Join(paths.Root, "staging", "core"), cleanupErr)
			}
			interrupted, err := core.InterruptedUpdate(ctx, store)
			if err != nil || interrupted {
				return errors.Join(cleanupErr, err)
			}
			return errors.Join(cleanupErr, platform.CleanupReplacedBinary(ctx, paths.CoreBinary))
		},
	}, nil
}

func schedulerSubscriptionRefresh(refresh func(context.Context, runtimeapi.Operation, string) (subscription.PublicProfile, error), now func() time.Time) func(context.Context, string) error {
	return func(ctx context.Context, id string) error {
		operation := runtimeapi.Operation{ID: "scheduler-" + id + "-" + now().UTC().Format("20060102T150405.000000000"), Source: "scheduler"}
		ctx = logging.WithOperation(ctx, logging.OperationMetadata{ID: operation.ID, Name: "subscription.refresh"})
		_, err := refresh(ctx, operation, id)
		return err
	}
}

func schedulerGeoIPRefresh(refresh func(context.Context, runtimeapi.Operation) (geoip.Status, error), now func() time.Time) func(context.Context) error {
	return func(ctx context.Context) error {
		operation := runtimeapi.Operation{ID: "scheduler-geoip-" + now().UTC().Format("20060102T150405.000000000"), Source: "scheduler"}
		ctx = logging.WithOperation(ctx, logging.OperationMetadata{ID: operation.ID, Name: "geoip.update"})
		_, err := refresh(ctx, operation)
		return err
	}
}

func runSchedulers(ctx context.Context, subscriptionRun, geoIPRun func(context.Context) error, reporter diagnostics.Reporter, onBackgroundError func(string, error)) error {
	report := func(component string, err error) {
		if diagnostics.AlreadyReported(err) {
			return
		}
		level, emit := diagnostics.FailureLevel(ctx, err)
		if !emit {
			return
		}
		if reporter != nil {
			reporter(ctx, diagnostics.Record{Component: component, Event: "background.failed", Level: level, Err: err})
		} else if onBackgroundError != nil && !diagnostics.NormalCancellation(ctx, err) {
			onBackgroundError(component, err)
		}
	}
	var schedulers sync.WaitGroup
	schedulers.Add(2)
	go func() {
		defer schedulers.Done()
		report("subscription-scheduler", subscriptionRun(ctx))
	}()
	go func() {
		defer schedulers.Done()
		report("geoip-scheduler", geoIPRun(ctx))
	}()
	<-ctx.Done()
	schedulers.Wait()
	return nil
}

func buildValidationRuntime(paths platform.Paths, settings config.Settings, daemonVersion string, options RuntimeBuildOptions) (*RuntimeAssembly, error) {
	return BuildValidationRuntime(context.Background(), paths, settings, daemonVersion, options)
}

// BuildValidationRuntime reads existing business objects without initializing
// after historical recovery, propagating private child lifetime cancellation.
func BuildValidationRuntime(ctx context.Context, paths platform.Paths, settings config.Settings, daemonVersion string, options RuntimeBuildOptions) (*RuntimeAssembly, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if options.Resources != nil {
		if recovery, ok := options.Resources.(interface {
			RecoverState(context.Context) (*config.Settings, error)
		}); ok {
			recovered, err := recovery.RecoverState(ctx)
			if err != nil {
				return nil, err
			}
			if recovered != nil {
				settings = recovered.Clone()
			}
		} else if err := options.Resources.Recover(ctx); err != nil {
			return nil, err
		}
	}
	setupRequired := options.InitialSetupRequired
	onboardingState, err := onboarding.Load(paths.Onboarding)
	if errors.Is(err, os.ErrNotExist) {
		setupRequired = true
	} else if err != nil {
		return nil, err
	} else {
		setupRequired = setupRequired || !onboardingState.Complete
	}
	info, err := os.Stat(paths.CoreBinary)
	if errors.Is(err, os.ErrNotExist) {
		setupRequired = true
	} else if err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, protocol.APIError{Code: protocol.CodeDataFailure, Message: "invalid installed core"}
	}
	if options.ValidationCore != nil {
		opened, err := core.OpenValidationCore(ctx, options.ValidationCore)
		if err != nil {
			return nil, err
		}
		if !opened {
			setupRequired = true
		}
	}
	catalog, err := subscription.Load(paths.SubscriptionCatalog)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if catalog.ActiveID != "" {
		index := catalog.Index(catalog.ActiveID)
		if index < 0 || catalog.Profiles[index].Generation == 0 {
			return nil, startupCacheError()
		}
	}
	for _, profile := range catalog.Profiles {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if profile.Generation == 0 {
			continue
		}
		file, err := os.Open(filepath.Join(paths.SubscriptionCache, profile.ID+".yaml"))
		if err != nil {
			return nil, diagnostics.Wrap(protocol.APIError{Code: protocol.CodeDataFailure, Message: "subscription cache is unavailable"}, err)
		}
		raw, readErr := io.ReadAll(io.LimitReader(validationContextReader{ctx: ctx, reader: file}, (16<<20)+1))
		if err = errors.Join(readErr, file.Close()); err != nil {
			return nil, err
		}
		document, err := subscription.ParseDocument(raw)
		if err != nil {
			return nil, err
		}
		if len(raw) > 16<<20 {
			return nil, protocol.APIError{Code: protocol.CodeDataFailure, Message: "subscription cache exceeds size limit"}
		}
		if profile.ID == catalog.ActiveID {
			subscription.ResolveFileReferences(document, profile.CacheBaseDir)
			if _, err := subscription.Generate(document, nil, settings); err != nil {
				return nil, err
			}
		}

	}
	store := state.NewStore(state.Snapshot{
		Version:   daemonVersion,
		StartedAt: time.Now().UTC(),
		Health:    "ok",
	})
	manager := runtimeapi.New(runtimeapi.Options{
		Store:              store,
		Settings:           settings,
		SettingsPath:       options.SettingsPath,
		Logging:            options.Logging,
		DiagnosticReporter: options.DiagnosticReporter,
		ServiceStatus:      options.ServiceStatus,
		InstallationStatus: installationStatusReader(options.InstallationInspect),
		OnBackgroundError:  options.OnBackgroundError,
		ValidationMode:     true,
		ActivationPhase:    options.ActivationPhase,
	})
	return &RuntimeAssembly{Manager: manager, Store: store, SetupRequired: setupRequired}, nil
}

// startupConfig derives runtime YAML only from persisted source authority.
func startupConfig(subscriptions *subscription.Service, settings config.Settings) ([]byte, error) {
	catalog := subscriptions.Snapshot()
	document := subscription.Document{"proxies": []any{}, "proxy-groups": []any{}, "rules": []any{"MATCH,DIRECT"}}
	if catalog.ActiveID != "" {
		index := catalog.Index(catalog.ActiveID)
		if index < 0 || catalog.Profiles[index].Generation == 0 {
			return nil, startupCacheError()
		}
		_, cached, err := subscriptions.ReadCache(catalog.ActiveID)
		if err != nil {
			return nil, startupCacheError(err)
		}
		document = cached
	}
	content, err := subscription.Generate(document, nil, settings)
	if err != nil {
		return nil, startupCacheError(err)
	}
	return content, nil
}
func startupCacheError(causes ...error) error {
	return diagnostics.Wrap(protocol.APIError{Code: protocol.CodeDataFailure, Message: "active subscription cache is unavailable"}, errors.Join(causes...))
}

type webMutationRuntime interface {
	SelectProxy(context.Context, runtimeapi.Operation, string, string) error
	CloseConnection(context.Context, runtimeapi.Operation, string) error
	CloseAllConnections(context.Context, runtimeapi.Operation) error
	EnableTun(context.Context, runtimeapi.Operation, bool) (protocol.TunStatus, error)
	DisableTun(context.Context, runtimeapi.Operation) (protocol.TunStatus, error)
}

// webMutator routes browser mutations through the daemon coordinator.
type webMutator struct {
	manager    webMutationRuntime
	reporter   diagnostics.Reporter
	now        func() time.Time
	readRandom func([]byte) (int, error)
}

func (m webMutator) SelectProxy(ctx context.Context, group, name string) error {
	op := runtimeapi.Operation{ID: "web-select-" + m.timestamp(), Source: "web"}
	ctx = logging.WithOperation(ctx, logging.OperationMetadata{ID: op.ID, Name: "proxy.select"})
	return m.reportResult(ctx, m.manager.SelectProxy(ctx, op, group, name))
}

func (m webMutator) CloseConnection(ctx context.Context, id string) error {
	op := runtimeapi.Operation{ID: "web-close-" + m.timestamp(), Source: "web"}
	ctx = logging.WithOperation(ctx, logging.OperationMetadata{ID: op.ID, Name: "connection.close"})
	return m.reportResult(ctx, m.manager.CloseConnection(ctx, op, id))
}

func (m webMutator) CloseAllConnections(ctx context.Context) error {
	op := runtimeapi.Operation{ID: "web-close-all-" + m.timestamp(), Source: "web"}
	ctx = logging.WithOperation(ctx, logging.OperationMetadata{ID: op.ID, Name: "connection.close_all"})
	return m.reportResult(ctx, m.manager.CloseAllConnections(ctx, op))
}

func (m webMutator) reportResult(ctx context.Context, err error) error {
	if m.reporter == nil || diagnostics.AlreadyReported(err) {
		return err
	}
	if err == nil {
		m.reporter(ctx, diagnostics.Record{Component: "web", Event: "mutation.succeeded", Level: slog.LevelInfo})
	} else if level, emit := diagnostics.FailureLevel(ctx, err); emit {
		m.reporter(ctx, diagnostics.Record{Component: "web", Event: "mutation.failed", Level: level, Err: err})
		err = diagnostics.MarkReported(err)
	}
	return err
}

func (m webMutator) timestamp() string {
	now := m.now
	if now == nil {
		now = time.Now
	}
	return now().UTC().Format("20060102T150405.000000000")
}

// ApplyConfigPatch applies one allowlisted configuration mutation via the coordinator.
func (m webMutator) ApplyConfigPatch(ctx context.Context, patch map[string]any) error {
	if raw, exists := patch["log-level"]; exists {
		level, ok := raw.(string)
		if level == "warning" {
			level = "warn"
		}
		if len(patch) != 1 || !ok || !config.ActiveLoggingLevel(level) {
			return protocol.APIError{Code: protocol.CodeInvalidArgument, Message: "invalid logging patch"}
		}
		owner, ok := m.manager.(interface {
			UpdateLogging(context.Context, runtimeapi.Operation, runtimeapi.LoggingUpdate) (protocol.LoggingStatus, error)
		})
		if !ok {
			return protocol.APIError{Code: protocol.CodeInvalidState, Message: "logging runtime is unavailable"}
		}
		op := runtimeapi.Operation{ID: "web-logging-" + m.newWebOperationID(), Source: "web"}
		ctx = logging.WithOperation(ctx, logging.OperationMetadata{ID: op.ID, Name: "logging.update"})
		_, err := owner.UpdateLogging(ctx, op, runtimeapi.LoggingUpdate{Level: &level})
		return m.reportResult(ctx, err)
	}
	if raw, exists := patch["mode"]; exists {
		mode, ok := raw.(string)
		if len(patch) != 1 || !ok || !protocol.ValidRoutingMode(mode) {
			return protocol.APIError{Code: protocol.CodeInvalidArgument, Message: "invalid routing patch"}
		}
		op := runtimeapi.Operation{ID: "web-routing-" + m.newWebOperationID(), Source: "web"}
		ctx = logging.WithOperation(ctx, logging.OperationMetadata{ID: op.ID, Name: "routing.update"})
		routing, ok := m.manager.(interface {
			UpdateRouting(context.Context, runtimeapi.Operation, string) (protocol.RoutingStatus, error)
		})
		if !ok {
			return protocol.APIError{Code: protocol.CodeInvalidState, Message: "routing mode is unavailable"}
		}
		_, err := routing.UpdateRouting(ctx, op, mode)
		return m.reportResult(ctx, err)
	}
	tunRaw, ok := patch["tun"]
	if !ok {
		return protocol.APIError{
			Code:    protocol.CodeUnsupportedMutation,
			Message: "unsupported config mutation",
		}
	}
	tun, ok := tunRaw.(map[string]any)
	if !ok {
		return protocol.APIError{
			Code:    protocol.CodeInvalidArgument,
			Message: "tun config must be an object",
		}
	}
	enable, ok := tun["enable"].(bool)
	if !ok {
		return protocol.APIError{
			Code:    protocol.CodeInvalidArgument,
			Message: "tun.enable must be a boolean",
		}
	}
	op := runtimeapi.Operation{ID: "web-tun-" + m.newWebOperationID(), Source: "web"}
	if enable {
		ctx = logging.WithOperation(ctx, logging.OperationMetadata{ID: op.ID, Name: "tun.enable"})
		_, err := m.manager.EnableTun(ctx, op, false)
		return m.reportResult(ctx, err)
	}
	ctx = logging.WithOperation(ctx, logging.OperationMetadata{ID: op.ID, Name: "tun.disable"})
	_, err := m.manager.DisableTun(ctx, op)
	return m.reportResult(ctx, err)
}

func (m webMutator) newWebOperationID() string {
	var value [16]byte
	readRandom := m.readRandom
	if readRandom == nil {
		readRandom = rand.Read
	}
	if _, err := readRandom(value[:]); err != nil {
		// Fallback keeps operation IDs unique enough for coordinator logging.
		return m.timestamp()
	}
	return hex.EncodeToString(value[:])
}

type validationContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r validationContextReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if len(b) > 32768 {
		b = b[:32768]
	}
	return r.reader.Read(b)
}
