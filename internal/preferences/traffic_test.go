package preferences

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenTrafficPreferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	for _, interval := range []int{1, 5, 15, 30} {
		data := []byte(fmt.Sprintf(`{"schema":"mihari.tui-preferences/v1","connections_columns":["host"],"traffic":{"enabled":true,"interval_seconds":%d,"retention_days":1000000,"include_lan":true}}`, interval))
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		p := s.Snapshot()
		if !p.TrafficConfigured || !p.Traffic.Enabled || !p.Traffic.IncludeLAN || p.Traffic.IntervalSeconds != interval || p.Traffic.RetentionDays != 1000000 {
			t.Fatalf("loaded traffic preferences %+v", p)
		}
	}
}

func TestOpenTrafficPreferences_InvalidConfiguration(t *testing.T) {
	for _, tt := range []struct{ interval, days int }{{10, 30}, {5, 0}, {5, 1000001}} {
		path := filepath.Join(t.TempDir(), "preferences.json")
		raw := fmt.Sprintf(`{"schema":"mihari.tui-preferences/v1","connections_columns":["host"],"traffic":{"interval_seconds":%d,"retention_days":%d}}`, tt.interval, tt.days)
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(path); !errors.Is(err, ErrInvalidTraffic) {
			t.Fatalf("settings %+v error=%v", tt, err)
		}
	}
}
func TestOpenTrafficPreferences_ViewOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	if err := os.WriteFile(path, []byte(`{"schema":"mihari.tui-preferences/v1","connections_columns":["host"],"traffic_include_lan":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	p := s.Snapshot()
	if p.TrafficConfigured || !p.Traffic.IncludeLAN || p.Traffic.Enabled {
		t.Fatalf("view-only preferences %+v", p)
	}
}
