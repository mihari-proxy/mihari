package traffic

import (
	"errors"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHistory_QueryAfterSQLiteConnectionReplacement(t *testing.T) {
	h, err := openHistory(filepath.Join(t.TempDir(), "traffic.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.db.Close(); err != nil {
			t.Error(err)
		}
	})
	h.db.SetMaxIdleConns(0)
	now := time.Now()
	b := newBatch()
	b.Seen = now
	b.Core[now.Truncate(time.Minute).Unix()] = bucket{TrafficBytes: protocol.TrafficBytes{Upload: 3}}
	q := protocol.TrafficQuery{Group: "program", Sort: "total", Outbound: "all", From: now, To: now}
	result, err := h.report(t.Context(), q, b)
	if err != nil || result.Core.Upload != 3 {
		t.Fatalf("core=%+v err=%v", result.Core, err)
	}
}

func TestHistory_DatabaseURICharactersStayInFilename(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "traffic#%question.sqlite")
	h, err := openHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.db.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		t.Fatalf("database missing or empty: %v", err)
	}
}
func TestHistory_RefusesLinkedDatabase(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "personal")
	if err := os.WriteFile(target, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "traffic.sqlite")
	if err := os.Symlink(target, path); err != nil {
		t.Skip(err)
	}
	_, err := openHistory(path)
	if !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("want invalid file, got %v", err)
	}
	contents, err := os.ReadFile(target)
	if err != nil || string(contents) != "unrelated" {
		t.Fatalf("link target changed: %q, %v", contents, err)
	}
}
