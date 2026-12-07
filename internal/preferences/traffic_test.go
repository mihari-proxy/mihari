package preferences

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenTrafficPreferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	data := []byte(`{"schema":"mihari.tui-preferences/v1","connections_columns":["host"],"traffic":{"enabled":true,"interval_seconds":15,"retention_days":1000000,"include_lan":true}}`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	p := s.Snapshot()
	if !p.TrafficConfigured || !p.Traffic.Enabled || !p.Traffic.IncludeLAN || p.Traffic.IntervalSeconds != 15 || p.Traffic.RetentionDays != 1000000 {
		t.Fatalf("loaded traffic preferences %+v", p)
	}
}
