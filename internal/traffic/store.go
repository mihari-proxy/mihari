package traffic

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/platform"

	_ "modernc.org/sqlite"
)

type history struct{ db *sql.DB }

const usageColumns = `minute INTEGER, kind TEXT, source TEXT, program_key TEXT, program TEXT, node_key TEXT, node TEXT, egress TEXT, outbound TEXT, instance TEXT, pending TEXT, up INTEGER, down INTEGER`
const counterColumns = `minute INTEGER, up INTEGER, down INTEGER, gap INTEGER`

func openHistory(path string) (*history, error) {
	for _, candidate := range []string{path, path + "-journal", path + "-wal", path + "-shm"} {
		info, err := os.Lstat(candidate)
		if err == nil && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("traffic database file %s: %w", candidate, os.ErrInvalid)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = file.Close(); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	uri := &url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(abs), "/")}
	params := url.Values{"_pragma": {"temp_store(MEMORY)"}}
	uri.RawQuery = params.Encode()
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA temp_store=MEMORY;
 CREATE TABLE IF NOT EXISTS usage (` + usageColumns + `);
 CREATE INDEX IF NOT EXISTS usage_minute ON usage(minute);
 CREATE INDEX IF NOT EXISTS usage_pending ON usage(pending) WHERE pending<>'';
 CREATE TABLE IF NOT EXISTS connection_usage (` + connectionColumns + `);
 CREATE TABLE IF NOT EXISTS connection_closures (` + closureColumns + `);
 CREATE INDEX IF NOT EXISTS closure_minute ON connection_closures(minute);
 CREATE INDEX IF NOT EXISTS connection_minute ON connection_usage(minute);
 CREATE INDEX IF NOT EXISTS connection_pending ON connection_usage(pending) WHERE pending<>'';
 CREATE TABLE IF NOT EXISTS counters (` + counterColumns + `);
 CREATE INDEX IF NOT EXISTS counters_minute ON counters(minute);
 CREATE TABLE IF NOT EXISTS progress (id INTEGER PRIMARY KEY CHECK(id=1), batch TEXT, seen INTEGER, saved INTEGER);
 CREATE TABLE IF NOT EXISTS gaps (lo INTEGER,hi INTEGER, stopped INTEGER);
 CREATE INDEX IF NOT EXISTS gap_end ON gaps(hi);
 `)
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return &history{db: db}, nil
}

func nodeIdentity(d Dimensions) (string, string) {
	key, _ := json.Marshal([]string{d.Subscription, d.Node, d.Provider}) // A slice of strings always encodes.
	label := d.Node
	if label == "" {
		label = "Unknown outbound"
	}
	if d.Outbound == "proxy" {
		sub := d.SubscriptionName
		if sub == "" {
			sub = d.Subscription
		}
		if sub == "" {
			sub = "Unknown subscription"
		}
		label = sub + " / " + label
		if d.Provider != "" {
			label += " (" + d.Provider + ")"
		} else {
			label += " (provider unknown)"
		}
	}
	return string(key), label
}

func insertBatch(ctx context.Context, tx *sql.Tx, b batch, preview bool) (resultErr error) {
	usage, counters := "usage", "counters"
	if preview {
		usage, counters = "preview_usage", "preview_counters"
	}
	stmt, err := tx.PrepareContext(ctx, "INSERT INTO "+usage+" VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)")
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, stmt.Close()) }()
	for f, v := range b.Facts {
		nk, nl := nodeIdentity(f.Dimensions)
		if _, err = stmt.ExecContext(ctx, f.Minute, f.Kind, f.Source, f.ProgramKey, f.Program, nk, nl, f.Egress, f.Outbound, f.Instance, f.Pending, v.Upload, v.Download); err != nil {
			return err
		}
	}
	for m, v := range b.Core {
		if _, err = tx.ExecContext(ctx, "INSERT INTO "+counters+" VALUES(?,?,?,?)", m, v.Upload, v.Download, v.Gap); err != nil {
			return err
		}
	}
	gapTable := "gaps"
	if preview {
		gapTable = "preview_gaps"
	}
	for _, g := range b.Gaps {
		if _, err = tx.ExecContext(ctx, "INSERT INTO "+gapTable+" VALUES(?,?,?)", g.Start, g.End, g.Stopped); err != nil {
			return err
		}
	}
	for key, instance := range b.Resolved {
		if preview {
			_, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO preview_resolved VALUES(?,?,?,?)", key, instance.Instance, instance.Path, instance.Container)
		} else {
			err = applyTrafficMatch(ctx, tx, usage, key, instance)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func applyTrafficMatch(ctx context.Context, tx *sql.Tx, table, key string, match platform.TrafficProcessMatch) error {
	_, err := tx.ExecContext(ctx, "UPDATE "+table+` SET pending='',instance=?1,kind=CASE WHEN ?4 THEN 'local' ELSE kind END,
	program_key=CASE WHEN program_key='' AND ?2<>'' THEN 'path:'||?2 ELSE program_key END,
	program=CASE WHEN program_key='' THEN ?2 ELSE program END
	WHERE pending=?3 AND pending<>''`, match.Instance, match.Path, key, match.Container)
	return err
}

func (h *history) save(ctx context.Context, id string, b batch, stamp time.Time) (resultErr error) {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx, &resultErr)
	var saved string
	err = tx.QueryRowContext(ctx, "SELECT batch FROM progress WHERE id=1").Scan(&saved)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if saved == id {
		return nil
	}
	if err = writeConnections(ctx, tx, b, nil); err != nil {
		return fmt.Errorf("write sampled connections: %w", err)
	}
	if err = insertBatch(ctx, tx, b, false); err != nil {
		return fmt.Errorf("write usage: %w", err)
	}
	var seen int64
	if !b.Seen.IsZero() {
		seen = b.Seen.UnixNano()
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO progress VALUES(1,?,?,?) ON CONFLICT(id) DO UPDATE SET batch=excluded.batch,seen=max(progress.seen,excluded.seen),saved=excluded.saved`, id, seen, stamp.UnixNano())
	if err != nil {
		return err
	}
	return tx.Commit()
}

func rollback(tx *sql.Tx, resultErr *error) {
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		*resultErr = errors.Join(*resultErr, err)
	}
}

func (h *history) prune(ctx context.Context, now time.Time, days int) (resultErr error) {
	if !protocol.ValidTrafficRetention(days) {
		return errors.New("invalid retention days")
	}
	cutoff := retentionCutoff(now, days)
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx, &resultErr)
	if _, err = tx.ExecContext(ctx, "DELETE FROM gaps WHERE hi < ?", cutoff); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE gaps SET lo=? WHERE lo<?", cutoff, cutoff); err != nil {
		return err
	}
	for _, table := range []string{"usage", "counters", "connection_usage", "connection_closures"} {
		if _, err = tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE minute<?", cutoff); err != nil {
			return err
		}
	}
	return tx.Commit()
}
