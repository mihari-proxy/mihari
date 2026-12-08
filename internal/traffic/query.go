package traffic

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/mihari-proxy/mihari/internal/platform"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/traffic/usagefmt"
)

// ErrQuery identifies unsupported history filters or query ranges.
var ErrQuery = errors.New("invalid traffic history query")

type dimension struct{ key, label string }

var groups = map[string]dimension{
	"program": {"actual_key", "coalesce(nullif(actual_program,''),'Unknown program')"},
	"source":  {"source", "coalesce(nullif(source,''),'Unknown source')"},
	"node":    {"node_key", "node"},
	"egress":  {"egress", "coalesce(nullif(egress,''),'No override')"},
	"process": {"actual", "coalesce(nullif(actual,''),'Unknown process instance')"},
}

// Both sampled connections and minute totals use the same pending resolution.
const resolvedColumns = `CASE WHEN r.container THEN 'local' ELSE s.kind END AS actual_kind,coalesce(r.instance,s.instance) AS actual,
 CASE WHEN s.program_key='' AND coalesce(r.path,'')<>'' THEN 'path:'||r.path ELSE s.program_key END AS actual_key,
 CASE WHEN s.program_key='' THEN coalesce(nullif(r.path,''),s.program) ELSE s.program END AS actual_program`

const usageView = `WITH all_usage AS (SELECT * FROM usage WHERE minute BETWEEN ? AND ? UNION ALL SELECT * FROM preview_usage WHERE minute BETWEEN ? AND ?),
 observed AS (SELECT s.*,` + resolvedColumns + ` FROM all_usage s LEFT JOIN preview_resolved r ON s.pending=r.key) `
const counterView = `WITH observations AS (SELECT * FROM counters WHERE minute BETWEEN ? AND ? UNION ALL SELECT * FROM preview_counters WHERE minute BETWEEN ? AND ?) `

func validate(q protocol.TrafficQuery) (protocol.TrafficQuery, error) {
	if q.Limit == 0 {
		q.Limit = 40
	}
	if q.Points == 0 {
		q.Points = 60
	}
	if q.From.IsZero() || q.To.Before(q.From) || q.To.Year() > 9999 || q.From.Year() < 1 ||
		q.Offset < 0 || q.Limit < 1 || q.Limit > 200 || q.Points < 1 || q.Points > 500 {
		return q, ErrQuery
	}
	if _, ok := groups[q.Group]; !ok && q.Group != "connection" {
		return q, ErrQuery
	}
	switch q.Sort {
	case "upload", "download", "total", "name":
	default:
		return q, ErrQuery
	}
	switch q.Outbound {
	case "all", "proxy", "direct":
	default:
		return q, ErrQuery
	}
	for k := range q.Filters {
		if _, ok := groups[k]; !ok {
			return q, ErrQuery
		}
	}
	return q, nil
}

func filterSQL(q protocol.TrafficQuery) (string, []any) {
	var clauses []string
	var args []any
	if q.Outbound != "all" {
		clauses = append(clauses, "outbound=?")
		args = append(args, q.Outbound)
	}
	keys := make([]string, 0, len(q.Filters))
	for k := range q.Filters {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		clauses = append(clauses, groups[k].key+"=?")
		args = append(args, q.Filters[k])
	}
	if len(clauses) == 0 {
		return "1", args
	}
	return strings.Join(clauses, " AND "), args
}

func (h *history) report(ctx context.Context, q protocol.TrafficQuery, overlays ...batch) (result protocol.TrafficReport, resultErr error) {
	q, err := validate(q)
	if err != nil {
		return protocol.TrafficReport{}, err
	}
	var out protocol.TrafficReport
	out.Schema = "mihari/v1"
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer rollback(tx, &resultErr) // Rolls back the TEMP overlay after the consistent read.
	_, err = tx.ExecContext(ctx, `CREATE TEMP TABLE preview_gaps (lo INTEGER,hi INTEGER,stopped INTEGER); CREATE TEMP TABLE preview_usage (`+usageColumns+`); CREATE TEMP TABLE preview_counters (`+counterColumns+`); CREATE TEMP TABLE preview_resolved (key TEXT PRIMARY KEY,instance TEXT,path TEXT,container INTEGER);`)
	if err != nil {
		return out, err
	}
	lo, hi := q.From.Truncate(time.Minute).Unix(), q.To.Truncate(time.Minute).Unix()
	var preview *connectionPreview
	if q.Group == "connection" {
		preview = &connectionPreview{query: q, from: lo, to: hi, resolved: map[string]platform.TrafficProcessMatch{}}
		for _, b := range overlays {
			maps.Copy(preview.resolved, b.Resolved)
		}
		if _, err = tx.ExecContext(ctx, "CREATE TEMP TABLE preview_connections ("+connectionColumns+"); CREATE TEMP TABLE preview_closures ("+closureColumns+")"); err != nil {
			return out, err
		}
	}
	for _, pending := range overlays {
		if preview != nil {
			if err = writeConnections(ctx, tx, pending, preview); err != nil {
				return out, err
			}
		}
		if err = insertBatch(ctx, tx, pending, true); err != nil {
			return out, err
		}
	}
	var sampled, saved int64
	err = tx.QueryRowContext(ctx, "SELECT seen,saved FROM progress WHERE id=1").Scan(&sampled, &saved)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if sampled != 0 {
		out.LastSample = time.Unix(0, sampled)
	}
	if saved != 0 {
		out.LastSaved = time.Unix(0, saved)
	}
	for _, pending := range overlays {
		if pending.Seen.After(out.LastSample) {
			out.LastSample = pending.Seen
		}
	}
	var first sql.NullInt64
	if err = tx.QueryRowContext(ctx, "SELECT min(minute) FROM (SELECT min(minute) AS minute FROM counters UNION ALL SELECT min(minute) FROM preview_counters UNION ALL SELECT min(lo) FROM gaps UNION ALL SELECT min(lo) FROM preview_gaps)").Scan(&first); err != nil {
		return out, err
	}
	if first.Valid {
		out.Earliest = time.Unix(first.Int64, 0)
	}
	bounds := []any{lo, hi, lo, hi}
	if err = tx.QueryRowContext(ctx, counterView+"SELECT coalesce(sum(up),0),coalesce(sum(down),0) FROM observations", bounds...).Scan(&out.Core.Upload, &out.Core.Download); err != nil {
		return out, err
	}
	where, extra := filterSQL(q)
	args := append(bounds[:len(bounds):len(bounds)], extra...)
	if err = tx.QueryRowContext(ctx, usageView+"SELECT coalesce(sum(up),0),coalesce(sum(down),0) FROM observed WHERE actual_kind='unknown' AND "+where, args...).Scan(&out.UnknownSource.Upload, &out.UnknownSource.Download); err != nil {
		return out, err
	}
	scope := "actual_kind='local'"
	if q.IncludeLAN {
		scope = "actual_kind IN ('local','lan')"
	}
	where = " FROM observed WHERE " + scope + " AND " + where
	if q.Group == "connection" {
		if err := readConnections(ctx, tx, q, where, args, &out); err != nil {
			return out, err
		}
		return out, nil
	}
	if err := readRanking(ctx, tx, q, where, args, &out); err != nil {
		return out, err
	}
	minuteCount := (hi-lo)/60 + 1
	width := (minuteCount + int64(q.Points) - 1) / int64(q.Points) * 60
	bucketExpr := fmt.Sprintf("(%d+(minute-(%d))/%d*%d)", lo, lo, width, width)
	series := map[int64]protocol.TrafficPoint{}
	for _, part := range []struct {
		sql  string
		args []any
	}{
		{usageView + "SELECT " + bucketExpr + ",sum(up),sum(down),0" + where + " GROUP BY 1", args},
		{counterView + "SELECT " + bucketExpr + ",0,0,max(gap) FROM observations GROUP BY 1", bounds},
	} {
		rs, err := tx.QueryContext(ctx, part.sql, part.args...)
		if err != nil {
			return out, err
		}
		for rs.Next() {
			var p protocol.TrafficPoint
			if err := rs.Scan(&p.Minute, &p.Upload, &p.Download, &p.Gap); err != nil {
				return out, errors.Join(err, rs.Close())
			}
			prior := series[p.Minute]
			p.Upload += prior.Upload
			p.Download += prior.Download
			p.Gap = p.Gap || prior.Gap
			series[p.Minute] = p
		}
		if err = errors.Join(rs.Err(), rs.Close()); err != nil {
			return out, err
		}
	}
	gapRows, err := tx.QueryContext(ctx, "SELECT lo,hi,stopped FROM gaps WHERE hi>=? AND lo<=? UNION ALL SELECT lo,hi,stopped FROM preview_gaps WHERE hi>=? AND lo<=?", lo, hi, lo, hi)
	if err != nil {
		return out, err
	}
	for gapRows.Next() {
		var a, z int64
		var stopped bool
		if err := gapRows.Scan(&a, &z, &stopped); err != nil {
			return out, errors.Join(err, gapRows.Close())
		}
		for at := lo + (max(lo, a)-lo)/width*width; at <= min(hi, z); at += width {
			p := series[at]
			p.Minute = at
			p.Gap = true
			p.Stopped = p.Stopped || stopped
			series[at] = p
		}
	}
	if err = errors.Join(gapRows.Err(), gapRows.Close()); err != nil {
		return out, err
	}
	for _, p := range series {
		out.Trend = append(out.Trend, p)
	}
	sort.Slice(out.Trend, func(i, j int) bool { return out.Trend[i].Minute < out.Trend[j].Minute })
	return out, nil
}

func readRanking(ctx context.Context, tx *sql.Tx, q protocol.TrafficQuery, where string, args []any, out *protocol.TrafficReport) error {
	group := groups[q.Group]
	needle := strings.ToLower(strings.TrimSpace(q.Search))
	// With a search, the grouped scan below counts the matching rows.
	count := "0"
	if needle == "" {
		count = "count(DISTINCT " + group.key + ")"
	}
	if err := tx.QueryRowContext(ctx, usageView+"SELECT coalesce(sum(up),0),coalesce(sum(down),0),"+count+where, args...).Scan(&out.Filtered.Upload, &out.Filtered.Download, &out.Count); err != nil {
		return err
	}
	order := map[string]string{"upload": "sum(up)", "download": "sum(down)", "total": "(sum(up)+sum(down))", "name": "min(" + group.label + ")"}[q.Sort]
	direction := " DESC"
	if q.Ascending {
		direction = " ASC"
	}
	query := usageView + "SELECT " + group.key + ",min(" + group.label + "),sum(up),sum(down)" + where + " GROUP BY " + group.key + " ORDER BY " + order + direction + "," + group.key
	if needle == "" {
		query += " LIMIT ? OFFSET ?"
		args = append(args[:len(args):len(args)], q.Limit, q.Offset)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var r protocol.TrafficRow
		if err := rows.Scan(&r.Key, &r.Label, &r.Upload, &r.Download); err != nil {
			return errors.Join(err, rows.Close())
		}
		if needle != "" {
			if !matchesRankedRow(r, needle) {
				continue
			}
			out.Count++
			if out.Count <= q.Offset || len(out.Rows) >= q.Limit {
				continue
			}
		}
		out.Rows = append(out.Rows, r)
	}
	return errors.Join(rows.Err(), rows.Close())
}

func matchesRankedRow(row protocol.TrafficRow, needle string) bool {
	if strings.Contains(strings.ToLower(row.Label), needle) {
		return true
	}
	upload, download := uint64(max(0, row.Upload)), uint64(max(0, row.Download))
	for _, bytes := range [...]uint64{upload, download, upload + download} {
		if strings.Contains(strings.ToLower(usagefmt.Amount(bytes)), needle) {
			return true
		}
	}
	return false
}
