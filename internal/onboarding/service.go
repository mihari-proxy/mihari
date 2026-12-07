package onboarding

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/mihari-proxy/mihari/internal/config"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/diagnostics"
)

const (
	stateSchema  = "mihari.onboarding/v1"
	maxStateSize = 64 << 10
)

// State is the onboarding-owned persistent state.
type State struct {
	// TrafficChoicePending distinguishes a fresh instance from a legacy unfinished welcome.
	TrafficChoicePending bool
	TrafficEnabled       bool
	Complete             bool
}

type Options struct {
	StatePath            string
	InitialSetupRequired bool
	// OfferTrafficChoice marks a new installation whose first Setup should offer collection.
	OfferTrafficChoice   bool
	SaveState            func(string, State) (config.CommitResult, error)
	OnPersistenceWarning func(error)
}

type Status struct {
	TrafficChoice   *bool
	AllowLAN        bool
	Complete        bool
	MixedAddr       string
	ControllerAddr  string
	WebAddr         string
	RestartRequired bool
}

// Snapshot couples onboarding values with the global revision at which they were observed.
type Snapshot struct {
	Status   Status
	Revision uint64
}

type Update struct {
	TrafficEnabled *bool
	AllowLAN       *bool
	Complete       *bool
	MixedAddr      *string
	ControllerAddr *string
	WebAddr        *string
}

type persistedState struct {
	TrafficChoicePending bool   `json:"traffic_choice_pending,omitempty"`
	TrafficEnabled       bool   `json:"traffic_enabled,omitempty"`
	Schema               string `json:"schema"`
	Complete             bool   `json:"complete"`
}

type Service struct {
	mu                   sync.RWMutex
	statePath            string
	state                State
	saveState            func(string, State) (config.CommitResult, error)
	onPersistenceWarning func(error)
}

func Open(options Options) (*Service, error) {
	saver := options.SaveState
	if saver == nil {
		saver = saveState
	}
	state, err := loadState(options.StatePath)
	if errors.Is(err, os.ErrNotExist) {
		state = State{Complete: !options.InitialSetupRequired, TrafficChoicePending: options.OfferTrafficChoice}
		result, saveErr := saver(options.StatePath, state)
		if saveErr != nil {
			return nil, saveErr
		}
		if !result.Committed {
			return nil, dataError("persist onboarding state")
		}
		reportPersistenceWarning(options.OnPersistenceWarning, result.Warning)
	} else if err != nil {
		return nil, err
	}
	return &Service{
		statePath:            options.StatePath,
		state:                state,
		saveState:            saver,
		onPersistenceWarning: options.OnPersistenceWarning,
	}, nil
}

// State returns a snapshot of the onboarding-owned state.
func (s *Service) State() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// Update persists and publishes a completion-state update.
func (s *Service) Update(complete *bool) (State, error) {
	return s.UpdateSetup(complete, nil)
}

// UpdateSetup commits the traffic choice and completion marker in the same replacement.
func (s *Service) UpdateSetup(complete, traffic *bool) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.state.withCompletion(complete)
	if traffic != nil {
		next.TrafficEnabled = *traffic
	}
	if next == s.state {
		return s.state, nil
	}

	result, err := s.saveState(s.statePath, next)
	if err != nil {
		return State{}, err
	}
	if !result.Committed {
		return State{}, dataError("persist onboarding state")
	}
	s.state = next
	reportPersistenceWarning(s.onPersistenceWarning, result.Warning)
	return s.state, nil
}

func reportPersistenceWarning(report func(error), warning error) {
	if warning != nil && report != nil {
		report(fmt.Errorf("onboarding parent directory sync failed after commit: %w", warning))
	}
}

func loadState(path string) (State, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return State{}, err
	}
	return decodeState(raw)
}

func decodeState(raw []byte) (State, error) {
	if len(raw) > maxStateSize {
		return State{}, dataError("onboarding state is too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var persisted persistedState
	if err := decoder.Decode(&persisted); err != nil {
		return State{}, dataError("invalid onboarding state", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return State{}, dataError("onboarding state must contain one document", err)
	}
	if persisted.Schema != stateSchema {
		return State{}, dataError("unsupported onboarding state schema")
	}
	return State{TrafficChoicePending: persisted.TrafficChoicePending, Complete: persisted.Complete, TrafficEnabled: persisted.TrafficEnabled}, nil
}

// Load reads existing onboarding state without creating or repairing it.
func Load(path string) (State, error) { return loadState(path) }

func (s State) withCompletion(complete *bool) State {
	if complete != nil {
		s.Complete = *complete
		if *complete {
			s.TrafficChoicePending = false
		}
	}
	return s
}
func encodeState(state State) ([]byte, error) {
	raw, err := json.Marshal(persistedState{TrafficChoicePending: state.TrafficChoicePending, Schema: stateSchema, Complete: state.Complete, TrafficEnabled: state.TrafficEnabled})
	if err != nil {
		return nil, fmt.Errorf("encode onboarding state: %w", err)
	}
	return append(raw, '\n'), nil
}
func saveState(path string, state State) (config.CommitResult, error) {
	raw, err := encodeState(state)
	if err != nil {
		return config.CommitResult{}, err
	}
	return config.AtomicWriteWithCommit(path, raw, 0600)
}

func dataError(message string, causes ...error) error {
	public := protocol.APIError{Code: protocol.CodeDataFailure, Message: message}
	if cause := errors.Join(causes...); cause != nil {
		return diagnostics.Wrap(public, cause)
	}
	return public
}

// ResetAfterDataClear publishes incomplete onboarding after the reset owner committed its reset file.
func (s *Service) ResetAfterDataClear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = State{Complete: false}
}
