package app

import (
	"bytes"
	"os"
	"testing"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
)

func TestMigration_LeavesTrafficHistoryWithSourceInstance(t *testing.T) {
	fx := newMigrationFixture(t)
	files := []string{"traffic.sqlite", "traffic.sqlite-journal", "traffic.sqlite-wal", "traffic.sqlite-shm"}
	for _, name := range files {
		mustWrite(t, fx.source.osPath(name), []byte("historical bytes"))
	}
	opts := fx.options()
	prepared, err := prepareMigration(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.cleanup()
	for _, name := range files {
		if prepared.hasRel(name) {
			t.Fatalf("staged %s", name)
		}
		b, err := os.ReadFile(fx.source.osPath(name))
		if err != nil || !bytes.Equal(b, []byte("historical bytes")) {
			t.Fatalf("source %s changed: %v", name, err)
		}
	}
}

func TestMigration_RefusesTargetContainingTrafficHistory(t *testing.T) {
	for _, name := range []string{"traffic.sqlite", "traffic.sqlite-journal", "traffic.sqlite-wal", "traffic.sqlite-shm"} {
		t.Run(name, func(t *testing.T) {
			fx := newMigrationFixture(t)
			mustWrite(t, fx.target.osPath(name), []byte("different instance"))
			_, err := prepareMigration(t.Context(), fx.options())
			if apiCode(err) != protocol.CodeInvalidState {
				t.Fatalf("target accepted: %v", err)
			}
		})
	}
}
