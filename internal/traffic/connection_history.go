package traffic

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/mihomo"
)

type sampledKey struct {
	fact
	id string // Includes the managed core identity.
}

type sampledConnection struct {
	protocol.TrafficBytes
	last       time.Time
	connection mihomo.Connection
}

const connectionColumns = usageColumns + ", connection_key TEXT, seen INTEGER, snapshot BLOB"
const connectionView = `WITH samples AS (
 SELECT * FROM connection_usage WHERE minute BETWEEN ? AND ?
 UNION ALL SELECT * FROM preview_connections WHERE minute BETWEEN ? AND ?
), observed AS (
 SELECT s.*,coalesce(r.instance,s.instance) AS actual FROM samples s
 LEFT JOIN preview_resolved r ON s.pending=r.key
) `

func writeConnections(ctx context.Context, tx *sql.Tx, b batch, preview bool) (resultErr error) {
	table := "connection_usage"
	if preview {
		table = "preview_connections"
	}
	if len(b.Connections) > 0 {
		stmt, err := tx.PrepareContext(ctx, "INSERT INTO "+table+" VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)")
		if err != nil {
			return err
		}
		defer func() { resultErr = errors.Join(resultErr, stmt.Close()) }()
		for key, sample := range b.Connections {
			nk, nl := nodeIdentity(key.Dimensions)
			raw, err := json.Marshal(sample.connection.ControlConnection())
			if err != nil {
				return err
			}
			_, err = stmt.ExecContext(ctx, key.Minute, key.Kind, key.Source, key.ProgramKey, key.Program, nk, nl, key.Egress, key.Outbound, key.Instance, key.Pending, sample.Upload, sample.Download, key.id, sample.last.UnixNano(), raw)
			if err != nil {
				return err
			}
		}
	}
	if !preview {
		for key, instance := range b.Resolved {
			if _, err := tx.ExecContext(ctx, "UPDATE connection_usage SET pending='',instance=? WHERE pending=? AND pending<>''", instance, key); err != nil {
				return err
			}
		}
	}
	return nil
}

func readConnections(ctx context.Context, tx *sql.Tx, q protocol.TrafficQuery, where string, args []any, out *protocol.TrafficReport) error {
	// Older databases have aggregate usage but no sampled connection rows.
	if err := tx.QueryRowContext(ctx, usageView+"SELECT coalesce(sum(up),0),coalesce(sum(down),0)"+where, args...).Scan(&out.Filtered.Upload, &out.Filtered.Download); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, connectionView+"SELECT count(DISTINCT connection_key)"+where, args...).Scan(&out.Count); err != nil {
		return err
	}
	order := map[string]string{"upload": "sum(up)", "download": "sum(down)", "total": "sum(up)+sum(down)", "name": "connection_key"}[q.Sort]
	direction := " DESC"
	if q.Ascending {
		direction = " ASC"
	}
	// SQLite takes the bare snapshot column from the row yielding max(seen).
	query := connectionView + "SELECT sum(up),sum(down),max(seen),snapshot" + where + " GROUP BY connection_key ORDER BY " + order + direction + ",connection_key LIMIT ? OFFSET ?"
	rows, err := tx.QueryContext(ctx, query, append(args[:len(args):len(args)], q.Limit, q.Offset)...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var record protocol.TrafficConnection
		var stamp int64
		var raw []byte
		if err := rows.Scan(&record.Upload, &record.Download, &stamp, &raw); err != nil {
			return errors.Join(err, rows.Close())
		}
		if err := json.Unmarshal(raw, &record.Connection); err != nil {
			return errors.Join(err, rows.Close())
		}
		record.LastObserved = time.Unix(0, stamp)
		out.Connections = append(out.Connections, record)
	}
	return errors.Join(rows.Err(), rows.Close())
}
