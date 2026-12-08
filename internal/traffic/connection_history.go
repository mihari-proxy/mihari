package traffic

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/mihari-proxy/mihari/internal/platform"
	"math"
	"strings"
	"time"

	"github.com/mihari-proxy/mihari/internal/connection"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/mihomo"
)

type sampledKey struct {
	fact
	id string // Includes the managed core identity.
}

// Keep the observation only as long as there is a retained sample it can describe.
type observedClose struct {
	minute int64     // Minute of the last live sample.
	at     time.Time // First subsequent continuous sample in which the connection was absent.
}

type sampledConnection struct {
	protocol.TrafficBytes
	last         time.Time
	connection   mihomo.Connection
	rate         protocol.TrafficBytes
	rateObserved bool
}

func sampledByteRate(delta int64, seconds float64) int64 {
	rate := float64(delta) / seconds
	if rate >= math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(rate)
}

const closureColumns = "connection_key TEXT PRIMARY KEY, minute INTEGER, closed INTEGER"
const connectionColumns = usageColumns + ", connection_key TEXT, seen INTEGER, snapshot BLOB"
const connectionView = `WITH samples AS (
 SELECT * FROM connection_usage WHERE minute BETWEEN ? AND ?
 UNION ALL SELECT * FROM preview_connections WHERE minute BETWEEN ? AND ?
), observed AS (
 SELECT s.*,` + resolvedColumns + ` FROM samples s
 LEFT JOIN preview_resolved r ON s.pending=r.key
) `

type connectionPreview struct {
	resolved map[string]platform.TrafficProcessMatch
	query    protocol.TrafficQuery
	from, to int64
}

// accepts checks the immutable dimensions before encoding a pending snapshot.
// SQLite applies the process filter after joining resolutions from every batch.
func (p *connectionPreview) accepts(f fact) bool {
	if m, ok := p.resolved[f.Pending]; ok {
		f.applyMatch(m)
		f.Pending = ""
	}
	if f.Minute < p.from || f.Minute > p.to || (f.Kind != "local" && !(p.query.IncludeLAN && f.Kind == "lan")) {
		return false
	}
	if p.query.Outbound != "all" && f.Outbound != p.query.Outbound {
		return false
	}
	return p.matches("program", f.ProgramKey) && p.matches("source", f.Source) &&
		p.matches("egress", f.Egress) && (f.Pending != "" || p.matches("process", f.Instance))
}

func (p *connectionPreview) matches(dimension, value string) bool {
	key, filtered := p.query.Filters[dimension]
	return !filtered || key == value
}

func writeConnections(ctx context.Context, tx *sql.Tx, b batch, preview *connectionPreview) (resultErr error) {
	table := "connection_usage"
	if preview != nil {
		table = "preview_connections"
	}
	if len(b.Connections) > 0 {
		stmt, err := tx.PrepareContext(ctx, "INSERT INTO "+table+" VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)")
		if err != nil {
			return err
		}
		defer func() { resultErr = errors.Join(resultErr, stmt.Close()) }()
		for key, sample := range b.Connections {
			if preview != nil && !preview.accepts(key.fact) {
				continue
			}
			nk, nl := nodeIdentity(key.Dimensions)
			if preview != nil && !preview.matches("node", nk) {
				continue
			}
			conn := connection.Observe(sample.connection)
			conn.RateObserved = sample.rateObserved
			conn.UploadSpeed, conn.DownloadSpeed = sample.rate.Upload, sample.rate.Download
			raw, err := json.Marshal(conn)
			if err != nil {
				return err
			}
			_, err = stmt.ExecContext(ctx, key.Minute, key.Kind, key.Source, key.ProgramKey, key.Program, nk, nl, key.Egress, key.Outbound, key.Instance, key.Pending, sample.Upload, sample.Download, key.id, sample.last.UnixNano(), raw)
			if err != nil {
				return err
			}
		}
	}
	if len(b.Closures) > 0 {
		table := "connection_closures"
		if preview != nil {
			table = "preview_closures"
		}
		stmt, err := tx.PrepareContext(ctx, "INSERT OR REPLACE INTO "+table+" VALUES(?,?,?)")
		if err != nil {
			return err
		}
		defer func() { resultErr = errors.Join(resultErr, stmt.Close()) }()
		for key, event := range b.Closures {
			// Closures can describe already persisted samples, independently of the current batch.
			if preview != nil && (event.minute < preview.from || event.at.Truncate(time.Minute).Unix() > preview.to) {
				continue
			}
			if _, err := stmt.ExecContext(ctx, key, event.minute, event.at.UnixNano()); err != nil {
				return err
			}
		}
	}
	if preview == nil {
		for key, instance := range b.Resolved {
			if err := applyTrafficMatch(ctx, tx, table, key, instance); err != nil {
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
	// Group first so the sort uses the destination at the latest matching sample.
	grouped := connectionView + ", grouped AS (SELECT connection_key,sum(up) AS up,sum(down) AS down,max(seen) AS seen,snapshot,actual_key" + where + " GROUP BY connection_key)"
	table := "grouped"
	order := map[string]string{"upload": "up", "download": "down", "total": "up+down"}[q.Sort]
	if q.Sort == "name" {
		grouped += `, endpoints AS (
            SELECT *,coalesce(nullif(json_extract(CAST(snapshot AS TEXT),'$.metadata.host'),''),json_extract(CAST(snapshot AS TEXT),'$.metadata.destination_ip'),'') AS host,
                coalesce(json_extract(CAST(snapshot AS TEXT),'$.metadata.destination_port'),'') AS port
            FROM grouped
        )`
		table = "endpoints"
		order = `CASE WHEN host='' THEN json_extract(CAST(snapshot AS TEXT),'$.id')
                    WHEN port='' THEN host
                    WHEN instr(host,':')>0 THEN '['||host||']:'||port
                    ELSE host||':'||port END`
	}
	direction := " DESC"
	if q.Ascending {
		direction = " ASC"
	}
	// SQLite takes the bare snapshot column from the row yielding max(seen).
	const selected = " SELECT r.up,r.down,r.seen,r.snapshot,r.actual_key,coalesce(p.closed,d.closed) FROM "
	query := grouped + selected + table + " r LEFT JOIN preview_closures p USING(connection_key) LEFT JOIN connection_closures d USING(connection_key)" + " ORDER BY " + order + direction + ",connection_key LIMIT ? OFFSET ?"
	rows, err := tx.QueryContext(ctx, query, append(args[:len(args):len(args)], q.Limit, q.Offset)...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var record protocol.TrafficConnection
		var stamp int64
		var closed sql.NullInt64
		var raw []byte
		var programKey string
		if err := rows.Scan(&record.Upload, &record.Download, &stamp, &raw, &programKey, &closed); err != nil {
			return errors.Join(err, rows.Close())
		}
		var snapshot connection.Record
		if err := json.Unmarshal(raw, &snapshot); err != nil {
			return errors.Join(err, rows.Close())
		}
		if path, ok := strings.CutPrefix(programKey, "path:"); ok && snapshot.Metadata.ProcessPath == "" {
			snapshot.Metadata.ProcessPath = path
		}
		record.Connection, record.RateObserved = snapshot.ControlConnection(), snapshot.RateObserved
		record.LastObserved = time.Unix(0, stamp)
		if closed.Valid && closed.Int64 > stamp {
			at := time.Unix(0, closed.Int64)
			if !at.Truncate(time.Minute).After(q.To) {
				record.Connection.ClosedAt = at
			}
		}
		out.Connections = append(out.Connections, record)
	}
	return errors.Join(rows.Err(), rows.Close())
}
