//go:build linux || darwin

package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMigrationSourceTop_LeavesLargeHistoryUnhashed(t *testing.T) {
	root := t.TempDir()
	db, err := os.Create(filepath.Join(root, "traffic.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(db.Truncate(migrationBinaryMax+1), db.Close()); err != nil {
		t.Fatal(err)
	}
	cap, err := openReadOnlyMigrationRoot(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := cap.Close(); err != nil {
			t.Error(err)
		}
	})
	entries, err := migrationSourceTop(t.Context(), cap)
	if err != nil || len(entries) != 1 || !retainedTrafficHistory(entries[0]) || entries[0].Hash != "" {
		t.Fatalf("history: %+v, %v", entries, err)
	}
	if _, err := cap.List(t.Context(), "."); !errors.Is(err, errMigrationOversize) {
		t.Fatalf("generic tree validation skipped digest/limit: %v", err)
	}
}
