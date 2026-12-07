package onboarding

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/mihari-proxy/mihari/internal/config"
)

func TestSetupTrafficChoice_ReopensWithCompletion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "onboarding.json")
	s, err := Open(Options{StatePath: path, InitialSetupRequired: true})
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	if _, err = s.UpdateSetup(&yes, &yes); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(Options{StatePath: path})
	if err != nil {
		t.Fatal(err)
	}
	if state := reopened.State(); !state.Complete || !state.TrafficEnabled {
		t.Fatalf("reopened state %+v", state)
	}
}

func TestSetupTrafficChoice_FailedCompletionKeepsChoiceOff(t *testing.T) {
	cause := errors.New("synthetic failure")
	s, err := Open(Options{StatePath: filepath.Join(t.TempDir(), "onboarding.json"), InitialSetupRequired: true, SaveState: func(_ string, s State) (config.CommitResult, error) {
		if s.Complete {
			return config.CommitResult{}, cause
		}
		return config.CommitResult{Committed: true}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	if _, err = s.UpdateSetup(&yes, &yes); !errors.Is(err, cause) || s.State().TrafficEnabled || s.State().Complete {
		t.Fatalf("state %+v, %v", s.State(), err)
	}
}
