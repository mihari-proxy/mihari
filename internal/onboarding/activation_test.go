package onboarding

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPreparedUpdate_CheckPreviousRejectsUnknownStateFields(t *testing.T) {
	s, err := Open(Options{StatePath: filepath.Join(t.TempDir(), "onboarding.json"), InitialSetupRequired: true})
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := s.PrepareActivation(s.State(), boolPointer(true))
	if err != nil {
		t.Fatal(err)
	}
	if err := prepared.CheckPrevious([]byte(`{"schema":"mihari.onboarding/v1","complete":false}`)); err != nil {
		t.Fatal(err)
	}
	if err := prepared.CheckPrevious([]byte(`{"schema":"mihari.onboarding/v1","complete":false,"external":true}`)); err == nil {
		t.Fatal("unknown persisted field would be silently discarded during activation")
	}
	if s.State().Complete {
		t.Fatal("rejected activation changed service state")
	}
}

func TestActivationData_PreservesTrafficFieldsAndClearsPendingOnComplete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "onboarding.json")
	if err := os.WriteFile(path, []byte(`{"schema":"mihari.onboarding/v1","complete":false,"traffic_choice_pending":true,"traffic_enabled":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	svc, err := Open(Options{StatePath: path})
	if err != nil {
		t.Fatal(err)
	}
	for _, complete := range []*bool{nil, boolPointer(true)} {
		prepared, err := svc.PrepareActivation(svc.State(), complete)
		if err != nil {
			t.Fatal(err)
		}
		target, raw, err := prepared.ActivationData()
		if err != nil || target != path {
			t.Fatal(target, err)
		}
		saved, err := decodeState(raw)
		if err != nil || !saved.TrafficEnabled || saved.Complete != (complete != nil) || saved.TrafficChoicePending != (complete == nil) {
			t.Fatalf("target %s: %+v, %v", raw, saved, err)
		}
	}
}
