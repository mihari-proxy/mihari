package runtime

import (
	"context"

	"github.com/mihari-proxy/mihari/internal/config"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/diagnostics"
	"github.com/mihari-proxy/mihari/internal/onboarding"
	"github.com/mihari-proxy/mihari/internal/state"
	"github.com/mihari-proxy/mihari/internal/subscription"
)

func (m *Manager) OnboardingStatus(ctx context.Context) (onboarding.Snapshot, error) {
	if m.onboarding == nil {
		return onboarding.Snapshot{}, protocol.APIError{Code: protocol.CodeInvalidState, Message: "onboarding service is unavailable"}
	}
	if err := m.lockMaintenance(ctx); err != nil {
		return onboarding.Snapshot{}, err
	}
	defer m.unlock()
	return onboarding.Snapshot{
		Status:   m.composeOnboardingStatus(m.onboarding.State()),
		Revision: m.store.Load().Revision,
	}, nil
}

// SetupRequired derives required setup from effective runtime resources. Optional
// subscriptions/GeoIP and the historical welcome marker do not force onboarding.
func (m *Manager) SetupRequired(ctx context.Context) (bool, error) {
	if m.dataResetPending.Load() {
		return true, nil
	}
	if m.onboarding == nil {
		return false, nil
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := m.checkOpen(); err != nil {
		return false, err
	}
	// Readiness must remain readable while startup owns the mutation gate.
	// Only the restart marker was needed from the full onboarding snapshot.
	if m.onboardingRestartRequired.Load() {
		return true, nil
	}
	if m.preferences != nil && m.onboarding.State().TrafficChoicePending && !m.preferences.Snapshot().TrafficConfigured {
		return true, nil
	}
	local, err := m.LocalCore(ctx)
	return !local.Ready, err
}

func (m *Manager) UpdateOnboarding(ctx context.Context, operation Operation, update onboarding.Update) (onboarding.Snapshot, error) {

	result, err := m.doOperation(ctx, "onboarding:"+operation.ID, func(ctx context.Context) (any, error) {
		value, err := retrySetupPreparation(ctx, operation, func() (any, error) { return m.updateOnboardingAttempt(ctx, operation, update) })
		if err == nil {
			m.completeResetSetup(ctx, update.Complete)

			if snapshot, ok := value.(onboarding.Snapshot); ok {
				snapshot.Status = m.composeOnboardingStatus(m.onboarding.State())
				snapshot.Revision = m.store.Load().Revision
				value = snapshot
			}
		}
		return value, err
	})
	if err != nil {
		return onboarding.Snapshot{}, err
	}
	return result.(onboarding.Snapshot), nil
}

func (m *Manager) updateOnboardingAttempt(ctx context.Context, operation Operation, update onboarding.Update) (any, error) {
	if update.Complete != nil && *update.Complete && m.dataResetPending.Load() && m.onboardingRestartRequired.Load() {
		return nil, protocol.APIError{Code: protocol.CodeInvalidState, Message: "restart the daemon after data reset before completing Setup"}
	}
	if m.onboarding == nil {
		return nil, protocol.APIError{Code: protocol.CodeInvalidState, Message: "onboarding service is unavailable"}
	}
	if err := m.checkIfRevision(operation.IfRevision); err != nil {
		return nil, err
	}
	if update.TrafficEnabled != nil && (m.preferences == nil || update.Complete == nil || !*update.Complete || operation.ExecutionMode != protocol.ExecutionModeSetup || update.MixedAddr != nil || update.WebAddr != nil || update.ControllerAddr != nil || update.AllowLAN != nil) {
		return nil, protocol.APIError{Code: protocol.CodeInvalidArgument, Message: "traffic choice requires final setup completion"}
	}
	candidate, err := m.prepareSettings(applyEndpointUpdate(update))
	if err != nil {
		return nil, err
	}
	if update.Complete != nil && *update.Complete && m.dataResetPending.Load() && candidate.changed {
		return nil, protocol.APIError{Code: protocol.CodeInvalidState, Message: "save endpoint changes and restart the daemon before completing Setup"}
	}
	var catalog subscription.Catalog
	if m.trustedCore != nil {
		if m.subscriptions == nil {
			return nil, subscriptionsUnavailable()
		}
		catalog = m.subscriptions.Snapshot()
		generated, err := m.prepareCatalogConfigWithSettings(ctx, catalog, candidate.after, candidate.generation)
		if err != nil {
			return nil, err
		}
		defer func() { collectWarning(ctx, "onboarding", "candidate.cleanup.failed", generated.cleanup()) }()
		// The controller and health clients retain startup endpoints.
		// Validate now; daemon restart regenerates and publishes using
		// persisted settings before constructing those clients.
	}
	if err := m.lockSetupMutation(ctx, operation); err != nil {
		return nil, err
	}
	defer m.unlock()
	meta := state.CommandMeta{ID: operation.ID, Source: operation.Source, IfRevision: operation.IfRevision}
	if err := m.checkIfRevision(meta.IfRevision); err != nil {
		return nil, err
	}
	if candidate.generation != m.currentConfigGeneration() || m.trustedCore != nil && !sameActiveSubscription(catalog, m.subscriptions.Snapshot()) {
		return nil, preparationChanged(operation, "Setup endpoints", "configuration inputs changed during onboarding preparation")
	}
	if update.TrafficEnabled != nil {
		// F4 can acquire the mutation gate while the setup review is open.
		// A stale wizard cannot replace a preference committed by another client.
		already := m.onboarding.State()
		if (m.preferences.Snapshot().TrafficConfigured || already.Complete) && *update.TrafficEnabled != m.TUIPreferences().Traffic.Enabled {
			return nil, protocol.APIError{Code: protocol.CodeRevisionConflict, Message: "Traffic settings changed; reopen Setup to review"}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := m.saveSettingsCandidate(ctx, candidate); err != nil {
		return nil, err
	}

	updatedState, err := m.onboarding.UpdateSetup(update.Complete, update.TrafficEnabled)
	if err != nil {
		if candidate.changed {
			rollbackCandidate := settingsCandidate{
				before:  candidate.after,
				after:   candidate.before,
				changed: true,
			}
			rollback, rollbackErr := m.saveSettingsCandidate(ctx, rollbackCandidate)
			if rollbackErr != nil && !rollback.Committed {
				m.publishSettings(candidate)
				m.onboardingRestartRequired.Store(true)
				_, degradedErr := m.updateStateLocked(context.WithoutCancel(ctx), meta, func(snapshot state.Snapshot) (state.Snapshot, error) {
					degradedErr := m.enterMutationDegraded(&snapshot)
					return snapshot, degradedErr
				})
				return nil, degradedErr
			}
		}
		return nil, mapPersistError(err)
	}

	// UpdateSetup has committed the baseline even if the following revision publication fails.
	if update.TrafficEnabled != nil {
		m.notifyTrafficSettings()
	}
	m.publishSettings(candidate)
	if candidate.changed {
		m.onboardingRestartRequired.Store(true)
	}
	committed, err := m.updateStateLocked(context.WithoutCancel(ctx), meta, func(snapshot state.Snapshot) (state.Snapshot, error) {
		return snapshot, nil
	})
	if err != nil {
		return nil, err
	}
	return onboarding.Snapshot{
		Status:   m.composeOnboardingStatus(updatedState),
		Revision: committed.Revision,
	}, nil
}

func applyEndpointUpdate(update onboarding.Update) func(*config.Settings) error {
	return func(settings *config.Settings) error {
		if update.AllowLAN != nil {
			settings.AllowLAN = *update.AllowLAN
		}
		if update.MixedAddr != nil {
			settings.MixedAddr = *update.MixedAddr
		}
		if update.ControllerAddr != nil {
			settings.ControllerAddr = *update.ControllerAddr
		}
		if update.WebAddr != nil {
			settings.WebAddr = *update.WebAddr
		}
		return nil
	}
}

func (m *Manager) composeOnboardingStatus(onboardingState onboarding.State) onboarding.Status {
	settings := m.settingsSnapshot()
	var trafficChoice *bool
	if m.preferences != nil && !onboardingState.Complete && (onboardingState.TrafficChoicePending || m.dataResetPending.Load()) && !m.preferences.Snapshot().TrafficConfigured {
		enabled := true
		trafficChoice = &enabled
	}
	return onboarding.Status{TrafficChoice: trafficChoice,
		AllowLAN:        settings.AllowLAN,
		Complete:        onboardingState.Complete && !m.dataResetPending.Load(),
		MixedAddr:       settings.MixedAddr,
		ControllerAddr:  settings.ControllerAddr,
		WebAddr:         settings.WebAddr,
		RestartRequired: m.onboardingRestartRequired.Load(),
	}
}

func mapPersistError(err error) error {
	return diagnostics.Wrap(protocol.APIError{Code: protocol.CodeDataFailure, Message: "persist settings"}, err)
}
