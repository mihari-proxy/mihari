package runtime

import (
	"context"
	"errors"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/diagnostics"
	"github.com/mihari-proxy/mihari/internal/preferences"
	"github.com/mihari-proxy/mihari/internal/state"
)

func (m *Manager) TUIPreferences() preferences.Preferences {
	if m.preferences == nil {
		return preferences.Preferences{}
	}
	p := m.preferences.Snapshot()
	if !p.TrafficConfigured && m.onboarding != nil {
		p.Traffic.Enabled = m.onboarding.State().TrafficEnabled
	}
	return p
}

func (m *Manager) UpdateTUIPreferences(ctx context.Context, operation Operation, update preferences.Update) (preferences.Preferences, error) {
	result, err := m.doOperation(ctx, "preferences-tui:"+operation.ID, func(ctx context.Context) (any, error) {
		if m.preferences == nil {
			return nil, protocol.APIError{Code: protocol.CodeInvalidState, Message: "TUI preferences are unavailable"}
		}
		if err := m.lockMutation(ctx); err != nil {
			return nil, err
		}
		defer m.unlock()
		before := m.TUIPreferences().Traffic
		var updated preferences.Preferences
		_, err := m.updateStateLocked(ctx, state.CommandMeta{
			ID: operation.ID, Source: operation.Source, IfRevision: operation.IfRevision,
		}, func(snapshot state.Snapshot) (state.Snapshot, error) {
			if update.TrafficIncludeLAN != nil {
				if update.Traffic != nil {
					return snapshot, protocol.APIError{Code: protocol.CodeInvalidArgument, Message: "provide traffic settings or traffic_include_lan"}
				}
				cfg := m.TUIPreferences().Traffic
				cfg.IncludeLAN = *update.TrafficIncludeLAN
				update.Traffic = &cfg
			}
			var updateErr error
			updated, updateErr = m.preferences.Update(ctx, update)
			if updateErr != nil {
				return snapshot, preferenceMutationError(updateErr)
			}
			return snapshot, nil
		})
		if err != nil {
			return nil, err
		}
		if !updated.TrafficConfigured {
			updated = m.TUIPreferences()
		}
		after := updated.Traffic
		if before.Enabled != after.Enabled || before.IntervalSeconds != after.IntervalSeconds || before.RetentionDays != after.RetentionDays {
			m.notifyTrafficSettings()
		}
		return updated, nil
	})
	if err != nil {
		return preferences.Preferences{}, err
	}
	return result.(preferences.Preferences), nil
}

func preferenceMutationError(err error) error {
	if errors.Is(err, preferences.ErrInvalidTraffic) {
		return diagnostics.Wrap(protocol.APIError{Code: protocol.CodeInvalidArgument, Message: preferences.ErrInvalidTraffic.Error()}, err)
	}
	if errors.Is(err, preferences.ErrInvalidPerformance) {
		return diagnostics.Wrap(protocol.APIError{Code: protocol.CodeInvalidArgument, Message: "observation reuse seconds must be between 0 and 5"}, err)
	}
	if errors.Is(err, preferences.ErrInvalidLatencyConcurrency) {
		return diagnostics.Wrap(protocol.APIError{Code: protocol.CodeInvalidArgument, Message: "latency test concurrency must be between 1 and 50"}, err)
	}
	if errors.Is(err, preferences.ErrInvalidLogLevels) {
		return diagnostics.Wrap(protocol.APIError{Code: protocol.CodeInvalidArgument, Message: "invalid TUI log display levels"}, err)
	}
	if errors.Is(err, preferences.ErrInvalidColumns) {
		return diagnostics.Wrap(protocol.APIError{Code: protocol.CodeInvalidArgument, Message: "invalid TUI connections columns"}, err)
	}
	return diagnostics.Wrap(protocol.APIError{Code: protocol.CodeDataFailure, Message: "persist TUI preferences"}, err)
}
