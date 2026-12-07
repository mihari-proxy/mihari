package app

import (
	"errors"
	"testing"
)

func TestPurgeRecognizesOnlyTrafficDatabaseAndJournal(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"traffic.sqlite", "traffic.sqlite-journal", "traffic.sqlite-wal", "traffic.sqlite-shm"} {
		writeUninstallFixture(t, root, name)
	}
	targets := []UninstallTarget{{Path: root, Kind: "data"}}
	if err := CheckUninstallFiles(t.Context(), targets); err != nil {
		t.Fatal(err)
	}
	writeUninstallFixture(t, root, "traffic.sqlite.backup")
	var refusal *UninstallFileError
	if err := CheckUninstallFiles(t.Context(), targets); !errors.As(err, &refusal) {
		t.Fatalf("expected refusal for unrelated backup, got %v", err)
	}
}
