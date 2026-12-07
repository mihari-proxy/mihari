package setup

import (
	"context"
	"errors"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/diagnostics"
	"github.com/mihari-proxy/mihari/internal/platform"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

// ReadyMsg leaves an automatically resumed setup whose required resources are ready.
type ReadyMsg struct{}
type saveEndpointsStartMsg struct{}
type endpointsSavedMsg struct {
	cancelled bool
	gen       uint64
	status    protocol.OnboardingStatus
	err       error
}

// SetAutomatic selects state-derived recovery versus explicitly opening the wizard.
func (m *Model) SetAutomatic(automatic bool) {
	m.automatic = automatic
	m.resumePending = automatic
	m.step = stepEndpoints
}

// Automatic reports whether setup was entered to repair missing required state.
func (m *Model) Automatic() bool { return m.automatic }

// WaitingRestart reports saved configuration awaiting a new daemon instance.
func (m *Model) WaitingRestart() bool { return m.waitingRestart }

// SetEndpointRestartState shows service application without discarding setup input.
func (m *Model) SetEndpointRestartState(pending bool, message string) {
	m.restartApplying, m.restartMessage = pending, message
}

// ObserveDaemon supplies owner identity already available on the authenticated session.
func (m *Model) ObserveDaemon(status protocol.Status, core protocol.CoreStatus) {
	m.setupTargetAvailable = slices.Contains(status.Capabilities, protocol.CapabilitySetupTarget)
	m.statusUnsupported = !slices.Contains(status.Capabilities, protocol.OperationStatusCapability)
	m.portOwners = [3]int{core.PID, core.PID, status.PID}
	m.portRecovery = status.Health == "degraded" && slices.Contains(status.Capabilities, protocol.CapabilityOnboarding) && !slices.Contains(status.Capabilities, protocol.CapabilityCore)
}

// resumeFromState selects missing required setup from confirmed resources and restart state.
func (m *Model) resumeFromState() tea.Cmd {
	m.resumePending = false
	mixed, controller, web := m.endpointValues()
	if validateEndpoints(mixed, controller, web) != nil || ui.ValidateMixedLAN(mixed, m.status.AllowLAN) != nil || m.anyPortOccupied() {
		m.step = stepEndpoints
		return nil
	}
	if m.status.RestartRequired {
		m.waitingRestart = true
		m.step = stepEndpoints
		return m.applySavedEndpoints(false)
	}
	if m.portRecovery {
		m.step = stepEndpoints
		return nil
	}
	if !m.coreLocalLoaded {
		m.step = stepCore
		m.fail("Read core state", protocol.APIError{Code: protocol.CodeDaemonUnavailable, Message: "Core readiness could not be confirmed. Recheck before installing."})
		return nil
	}
	if m.coreLocal.LocalReady && m.automatic {
		if m.status.TrafficChoice != nil {
			m.step = stepReview
			return m.fetchServiceStatus()
		}
		return func() tea.Msg { return ReadyMsg{} }
	}
	m.step = stepCore
	return nil
}

// saveEndpointsPrompt explains immediate persistence and the required daemon restart.
func (m *Model) saveEndpointsPrompt() tea.Cmd {
	return func() tea.Msg {
		return ui.ConfirmationRequestMsg{Title: "Save and apply local endpoints?", Impact: "Save these ports and restart the installed Mihari service to apply them. Active connections will be interrupted. Administrator/root privileges are required for automatic restart.", Rollback: "Saved ports remain in place if service restart fails or setup is interrupted.", OnConfirm: func() tea.Msg { return saveEndpointsStartMsg{} }}
	}
}

// saveEndpoints submits endpoint targets in setup mode through the control client.
func (m *Model) saveEndpoints() tea.Cmd {
	if !m.setupTargetAvailable {
		return m.setupUpgradeRequired()
	}
	mixed, controller, web := m.endpointValues()
	ctx, gen, id := m.beginExecution("Saving local endpoints")
	client := m.client
	request := protocol.OnboardingUpdateRequest{OperationID: id, ExecutionMode: protocol.ExecutionModeSetup, MixedAddr: &mixed, ControllerAddr: &controller, WebAddr: &web}
	return func() tea.Msg {
		status, err := client.UpdateOnboarding(ctx, request)
		return endpointsSavedMsg{cancelled: diagnostics.NormalCancellation(ctx, err), gen: gen, status: status, err: err}
	}
}

// handleEndpointsSaved reconciles the current request before allowing restart or continuation.
func (m *Model) handleEndpointsSaved(msg endpointsSavedMsg) (ui.Page, tea.Cmd) {
	if msg.gen != m.executionGen {
		return m, nil
	}
	if m.cancelExecution != nil {
		m.cancelExecution()
		m.cancelExecution = nil
	}
	if m.cancelRequested || uncertainOutcome(msg.err) {
		m.loading, m.settling = true, true
		return m, m.settle()
	}
	m.loading = false
	if msg.err != nil {
		var api protocol.APIError
		if errors.As(msg.err, &api) && api.Code == protocol.CodeRevisionConflict {
			m.fail(ui.SetupChangedMessage, msg.err)
			return m, m.reloadInPlace()
		}
		m.fail("Save endpoints", msg.err)
		return m, nil
	}
	m.status, m.initial = msg.status, msg.status
	m.waitingRestart = msg.status.RestartRequired || m.portRecovery
	m.clearFailure()
	if !m.waitingRestart {
		m.step = stepCore
		return m, m.fetchCoreLocal()
	}
	return m, m.applySavedEndpoints(false)
}

func (m *Model) applySavedEndpoints(retry bool) tea.Cmd {
	request := ui.ApplySavedEndpointsMsg{Page: ui.PageSetup, Status: m.status, Retry: retry}
	return func() tea.Msg { return request }
}

// reloadInPlace refreshes daemon state while retaining the current page and input.
func (m *Model) reloadInPlace() tea.Cmd {
	m.refreshInPlace = true
	return m.Load()
}

// classifySetupPort treats an occupied endpoint as owned only when its PID is confirmed.
func classifySetupPort(address string, owner int, lookup func(string) (platform.TCPOccupant, bool)) portState {
	// Compatibility helper for availability-only callers; page probes keep the error.
	state, _ := classifySetupPortResult(address, owner, lookup)
	return state
}

func classifySetupPortResult(address string, owner int, lookup func(string) (platform.TCPOccupant, bool)) (portState, error) {
	state, err := probeEndpointResult(address)
	if state != portOccupied {
		return state, err
	}
	occupant, ok := lookup(address)
	if !ok || occupant.PID <= 0 {
		return portUnknown, err
	}
	hold := ui.ClassifyPortHold(false, occupant.PID, occupant.Process, owner)
	if hold.Kind == ui.PortHoldOwned {
		return portOwned, nil
	}
	return portOccupied, err
}

// loadResources returns values only; page fields remain owned by Update.
func loadResources(ctx context.Context, client Client, result onboardingResultMsg) onboardingResultMsg {
	// A failed core read leaves readiness unconfirmed; the page offers a
	// read-only retry rather than treating it as a missing core or a load failure.
	if core, err := client.Core(ctx); err == nil {
		result.core = &core
	} else {
		result.coreErr = err
	}
	if reader, ok := client.(subscriptionReader); ok {
		list, err := reader.Subscriptions(ctx)
		result.subscriptionsErr = err
		if err == nil {
			result.subscriptions = &list
		}
	}
	return result
}
