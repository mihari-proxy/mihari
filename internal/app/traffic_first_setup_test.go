package app

import (
	"os"
	"strings"

	"testing"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/onboarding"
	"github.com/mihari-proxy/mihari/internal/platform"
	"github.com/mihari-proxy/mihari/internal/preferences"
	runtimeapi "github.com/mihari-proxy/mihari/internal/runtime"
)

func TestTrafficFirstSetup_PreinstalledReadyCore(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		name := "new"
		if legacy {
			name = "upgrade"
		}
		t.Run(name, func(t *testing.T) {
			paths := platform.NewPaths(t.TempDir())
			if err := paths.EnsureDirs(); err != nil {
				t.Fatal(err)
			}
			writeFakeCoreBinary(t, paths.CoreBinary, "Mihomo Meta v1.19.0 windows amd64")
			if legacy {
				if err := os.WriteFile(paths.Onboarding, []byte(`{"schema":"mihari.onboarding/v1","complete":false}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			settings := testRuntimeSettings(t)
			settings.ControllerSecret = strings.Repeat("e", 64)
			open := func(fresh bool) *runtimeapi.Manager {
				a, err := BuildRuntimeWithOptions(paths, settings, "test", nil, nil, RuntimeBuildOptions{SettingsPath: paths.Settings, InitialSetupRequired: fresh})
				if err != nil {
					t.Fatal(err)
				}
				return a.Manager
			}
			m := open(!legacy)
			ctx := t.Context()
			required, err := m.SetupRequired(ctx)
			if err != nil || required == legacy {
				t.Fatalf("first readiness: required=%v err=%v", required, err)
			}
			if !legacy {
				yes := true
				if _, err := m.UpdateTUIPreferences(ctx, runtimeapi.Operation{ID: "view-only-before-setup"}, preferences.Update{TrafficIncludeLAN: &yes}); err != nil {
					t.Fatal(err)
				}
			}
			m = open(false)
			required, err = m.SetupRequired(ctx)
			if err != nil || required == legacy {
				t.Fatalf("resumed readiness: required=%v err=%v", required, err)
			}
			if legacy {
				return
			}
			yes := true
			if _, err := m.UpdateOnboarding(ctx, runtimeapi.Operation{ID: "complete", ExecutionMode: protocol.ExecutionModeSetup}, onboarding.Update{Complete: &yes, TrafficEnabled: &yes}); err != nil {
				t.Fatal(err)
			}
			m = open(false)
			required, err = m.SetupRequired(ctx)
			if err != nil || required || !m.TUIPreferences().Traffic.Enabled {
				t.Fatalf("completed: required=%v prefs=%+v err=%v", required, m.TUIPreferences(), err)
			}
		})
	}
}
