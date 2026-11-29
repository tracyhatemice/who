package storage

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

const (
	defaultPageLimit  = 50
	maxPageLimit      = 500
	defaultBuckets    = 24
	maxBuckets        = 120
	pruneBatchSize    = 5000
	millisPerSecond   = 1000
	secondsPerDay     = 86400
	millisPerDay      = secondsPerDay * millisPerSecond
	defaultWindowSpan = millisPerDay
)

// RecordIPChange inserts a new ip_history row (CreatedAt in Unix seconds) and returns its ID.
func (db *DB) RecordIPChange(ctx context.Context, entry IPHistoryEntry) (int64, error) {
	if entry.CreatedAt <= 0 {
		entry.CreatedAt = time.Now().Unix()
	}
	if entry.Source == "" {
		entry.Source = "iam"
	}

	res, err := db.sql.ExecContext(
		ctx,
		`INSERT INTO ip_history (iam, old_ip, new_ip, source, client_ip, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		entry.IAM,
		entry.OldIP,
		entry.NewIP,
		entry.Source,
		entry.ClientIP,
		entry.CreatedAt,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// InsertDeliveryLog inserts a delivery_logs row, storing HistoryID == 0 as SQL NULL.
//
//nolint:gocritic // hugeParam: value semantics match storage API contract.
func (db *DB) InsertDeliveryLog(ctx context.Context, entry DeliveryLogEntry) error {
	if entry.CreatedAt <= 0 {
		entry.CreatedAt = time.Now().UnixMilli()
	}

	var histID sql.NullInt64
	if entry.HistoryID > 0 {
		histID = sql.NullInt64{Int64: entry.HistoryID, Valid: true}
	}

	_, err := db.sql.ExecContext(
		ctx,
		`INSERT INTO delivery_logs (history_id, iam, kind, target_id, target, status, http_status, duration_ms, error, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		histID,
		entry.IAM,
		entry.Kind,
		entry.TargetID,
		entry.Target,
		entry.Status,
		entry.HTTPStatus,
		entry.DurationMs,
		entry.Error,
		entry.CreatedAt,
	)
	return err
}

// LatestDeliveriesByTarget returns the latest DeliveryLogEntry keyed by "<kind>:<target_id>" for target_id > 0.
func (db *DB) LatestDeliveriesByTarget(ctx context.Context) (map[string]DeliveryLogEntry, error) {
	rows, err := db.sql.QueryContext(
		ctx,
		`SELECT id, COALESCE(history_id, 0), iam, kind, target_id, target, status, http_status, duration_ms, error, created_at
		 FROM (
			SELECT id, history_id, iam, kind, target_id, target, status, http_status, duration_ms, error, created_at,
			       ROW_NUMBER() OVER (PARTITION BY kind, target_id ORDER BY created_at DESC, id DESC) AS rn
			FROM delivery_logs
			WHERE target_id > 0
		 )
		 WHERE rn = 1`,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := map[string]DeliveryLogEntry{}
	for rows.Next() {
		entry, scanErr := scanDeliveryLog(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		key := entry.Kind + ":" + strconv.FormatInt(entry.TargetID, 10)
		out[key] = entry
	}
	return out, rows.Err()
}

// QueryIPHistory returns paginated ip_history entries (for a plain iam, alias members, or globally) hydrated with deliveries.
func (db *DB) QueryIPHistory(
	ctx context.Context,
	iam string,
	members []string,
	limit int,
	cursor int64,
) ([]IPHistoryWithDeliveries, int64, error) {
	limit = clampLimit(limit)

	var conds []string
	var args []any

	if len(members) > 0 {
		placeholders := make([]string, len(members))
		for i, m := range members {
			placeholders[i] = "?"
			args = append(args, m)
		}
		conds = append(conds, "iam IN ("+strings.Join(placeholders, ",")+")")
	} else if iam != "" {
		conds = append(conds, "iam = ?")
		args = append(args, iam)
	}

	if cursor > 0 {
		cClause, cArgs, cErr := db.cursorClause(ctx, "ip_history", cursor)
		if cErr != nil {
			return nil, 0, cErr
		}
		conds = append(conds, cClause)
		args = append(args, cArgs...)
	}

	query := `SELECT id, iam, old_ip, new_ip, source, client_ip, created_at FROM ip_history`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY created_at DESC, id DESC LIMIT ?"
	args = append(args, limit+1)

	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	items := []IPHistoryWithDeliveries{}
	for rows.Next() {
		var h IPHistoryEntry
		if scanErr := rows.Scan(&h.ID, &h.IAM, &h.OldIP, &h.NewIP, &h.Source, &h.ClientIP, &h.CreatedAt); scanErr != nil {
			return nil, 0, scanErr
		}
		items = append(items, IPHistoryWithDeliveries{
			IPHistoryEntry: h,
			Deliveries:     []DeliveryLogEntry{},
		})
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, 0, rowsErr
	}
	_ = rows.Close()

	var nextCursor int64
	if len(items) > limit {
		items = items[:limit]
		nextCursor = items[limit-1].ID
	}

	if hydErr := db.hydrateHistoryDeliveries(ctx, items); hydErr != nil {
		return nil, 0, hydErr
	}
	return items, nextCursor, nil
}

func (db *DB) hydrateHistoryDeliveries(ctx context.Context, items []IPHistoryWithDeliveries) error {
	if len(items) == 0 {
		return nil
	}

	placeholders := make([]string, len(items))
	args := make([]any, len(items))
	indexByID := make(map[int64]int, len(items))
	for i := range items {
		placeholders[i] = "?"
		args[i] = items[i].ID
		indexByID[items[i].ID] = i
	}

	query := `SELECT id, COALESCE(history_id, 0), iam, kind, target_id, target, status, http_status, duration_ms, error, created_at
		FROM delivery_logs
		WHERE history_id IN (` + strings.Join(placeholders, ",") + `)
		ORDER BY created_at ASC, id ASC`

	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		d, scanErr := scanDeliveryLog(rows)
		if scanErr != nil {
			return scanErr
		}
		if idx, ok := indexByID[d.HistoryID]; ok {
			items[idx].Deliveries = append(items[idx].Deliveries, d)
		}
	}
	return rows.Err()
}

// BatchInsertAccessLogs inserts multiple AccessLogEntry rows in a single SQLite transaction.
func (db *DB) BatchInsertAccessLogs(ctx context.Context, entries []AccessLogEntry) error {
	if len(entries) == 0 {
		return nil
	}

	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(
		ctx,
		`INSERT INTO access_logs (kind, method, path, iam, client_ip, result_ip, status_code, changed, duration_us, user_agent, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
	)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()

	nowMs := time.Now().UnixMilli()
	for i := range entries {
		e := &entries[i]
		ts := e.CreatedAt
		if ts <= 0 {
			ts = nowMs
		}
		if _, execErr := stmt.ExecContext(
			ctx,
			e.Kind,
			e.Method,
			e.Path,
			e.IAM,
			e.ClientIP,
			e.ResultIP,
			e.StatusCode,
			boolToInt(e.Changed),
			e.DurationUs,
			e.UserAgent,
			ts,
		); execErr != nil {
			return execErr
		}
	}
	return tx.Commit()
}

// QueryAccessLogs returns filtered access log items with keyset pagination and a time-bucketed histogram.
//
//nolint:gocritic // hugeParam: value semantics match storage API contract.
func (db *DB) QueryAccessLogs(ctx context.Context, filter AccessLogFilter) (AccessLogPage, error) {
	limit := clampLimit(filter.Limit)
	buckets := clampBuckets(filter.Buckets)

	baseConds, baseArgs := buildAccessFilterConds(&filter)

	itemConds := append([]string{}, baseConds...)
	itemArgs := append([]any{}, baseArgs...)
	if filter.Cursor > 0 {
		cClause, cArgs, cErr := db.cursorClause(ctx, "access_logs", filter.Cursor)
		if cErr != nil {
			return AccessLogPage{}, cErr
		}
		itemConds = append(itemConds, cClause)
		itemArgs = append(itemArgs, cArgs...)
	}

	query := `SELECT id, kind, method, path, iam, client_ip, result_ip, status_code, changed, duration_us, user_agent, created_at FROM access_logs`
	if len(itemConds) > 0 {
		query += " WHERE " + strings.Join(itemConds, " AND ")
	}
	query += " ORDER BY created_at DESC, id DESC LIMIT ?"
	itemArgs = append(itemArgs, limit+1)

	rows, err := db.sql.QueryContext(ctx, query, itemArgs...)
	if err != nil {
		return AccessLogPage{}, err
	}
	defer func() { _ = rows.Close() }()

	items := []AccessLogEntry{}
	for rows.Next() {
		var e AccessLogEntry
		var changedInt int
		if scanErr := rows.Scan(
			&e.ID,
			&e.Kind,
			&e.Method,
			&e.Path,
			&e.IAM,
			&e.ClientIP,
			&e.ResultIP,
			&e.StatusCode,
			&changedInt,
			&e.DurationUs,
			&e.UserAgent,
			&e.CreatedAt,
		); scanErr != nil {
			return AccessLogPage{}, scanErr
		}
		e.Changed = changedInt != 0
		items = append(items, e)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return AccessLogPage{}, rowsErr
	}
	_ = rows.Close()

	var nextCursor int64
	if len(items) > limit {
		items = items[:limit]
		nextCursor = items[limit-1].ID
	}

	hist, err := db.queryAccessHistogram(ctx, filter.FromMs, filter.ToMs, buckets, baseConds, baseArgs)
	if err != nil {
		return AccessLogPage{}, err
	}

	return AccessLogPage{
		Items:      items,
		NextCursor: nextCursor,
		Histogram:  hist,
	}, nil
}

func buildAccessFilterConds(f *AccessLogFilter) (conds []string, args []any) {
	if f.FromMs > 0 {
		conds = append(conds, "created_at >= ?")
		args = append(args, f.FromMs)
	}
	if f.ToMs > 0 {
		conds = append(conds, "created_at <= ?")
		args = append(args, f.ToMs)
	}
	if f.Kind != "" {
		conds = append(conds, "kind = ?")
		args = append(args, f.Kind)
	}
	if f.IAM != "" {
		conds = append(conds, "iam = ?")
		args = append(args, f.IAM)
	}
	if f.ClientIP != "" {
		conds = append(conds, "client_ip = ?")
		args = append(args, f.ClientIP)
	}
	if f.ChangedOnly {
		conds = append(conds, "changed = 1")
	}
	if f.ErrorsOnly {
		conds = append(conds, "status_code >= 400")
	}
	if f.Query != "" {
		pat := "%" + escapeLike(f.Query) + "%"
		conds = append(conds, `(iam LIKE ? ESCAPE '\' OR client_ip LIKE ? ESCAPE '\' OR result_ip LIKE ? ESCAPE '\' OR path LIKE ? ESCAPE '\')`)
		args = append(args, pat, pat, pat, pat)
	}
	return conds, args
}

func (db *DB) resolveHistogramWindow(
	ctx context.Context,
	fromMs, toMs int64,
	buckets int,
	conds []string,
	condArgs []any,
) (startMs, endMs int64, err error) {
	endMs = toMs
	if endMs <= 0 {
		endMs = time.Now().UnixMilli()
	}

	startMs = fromMs
	if startMs <= 0 {
		startMs, endMs, err = db.detectAccessBounds(ctx, endMs, conds, condArgs)
		if err != nil {
			return 0, 0, err
		}
	}

	if endMs <= startMs {
		endMs = startMs + int64(buckets)*millisPerSecond
	}
	return startMs, endMs, nil
}

func (db *DB) detectAccessBounds(
	ctx context.Context,
	fallbackEndMs int64,
	conds []string,
	condArgs []any,
) (startMs, endMs int64, err error) {
	minQuery := `SELECT COALESCE(MIN(created_at), 0), COALESCE(MAX(created_at), 0) FROM access_logs`
	if len(conds) > 0 {
		minQuery += " WHERE " + strings.Join(conds, " AND ")
	}

	var minTs, maxTs int64
	if err = db.sql.QueryRowContext(ctx, minQuery, condArgs...).Scan(&minTs, &maxTs); err != nil {
		return 0, 0, err
	}
	if minTs == 0 {
		return fallbackEndMs - defaultWindowSpan, fallbackEndMs, nil
	}
	if maxTs > fallbackEndMs {
		fallbackEndMs = maxTs
	}
	return minTs, fallbackEndMs, nil
}

func (db *DB) queryAccessHistogram(
	ctx context.Context,
	fromMs, toMs int64,
	buckets int,
	conds []string,
	condArgs []any,
) ([]HistogramBucket, error) {
	startMs, endMs, err := db.resolveHistogramWindow(ctx, fromMs, toMs, buckets, conds, condArgs)
	if err != nil {
		return nil, err
	}

	bucketWidth := (endMs - startMs + int64(buckets) - 1) / int64(buckets)
	if bucketWidth <= 0 {
		bucketWidth = 1
	}

	hist := make([]HistogramBucket, buckets)
	for i := range buckets {
		hist[i].BucketStartMs = startMs + int64(i)*bucketWidth
	}

	args := make([]any, 0, 3+len(condArgs))
	args = append(args, buckets-1, startMs, bucketWidth)
	args = append(args, condArgs...)

	query := `SELECT MIN(?, MAX(0, (created_at - ?) / ?)) AS bucket_idx, kind, COUNT(*) FROM access_logs`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " GROUP BY bucket_idx, kind"

	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var idx int
		var kind string
		var cnt int64
		if scanErr := rows.Scan(&idx, &kind, &cnt); scanErr != nil {
			return nil, scanErr
		}
		addHistogramCount(hist, idx, kind, cnt)
	}
	return hist, rows.Err()
}

func addHistogramCount(hist []HistogramBucket, idx int, kind string, cnt int64) {
	if idx < 0 || idx >= len(hist) {
		return
	}
	switch kind {
	case "iam":
		hist[idx].IAM += cnt
	case "whois":
		hist[idx].Whois += cnt
	case "whoami", "whoami_headers":
		hist[idx].Whoami += cnt
	}
}

// InsertAuditLog inserts a new audit_logs row (CreatedAt in Unix milliseconds).
//
//nolint:gocritic // hugeParam: value semantics match storage API contract.
func (db *DB) InsertAuditLog(ctx context.Context, entry AuditLogEntry) error {
	if entry.CreatedAt <= 0 {
		entry.CreatedAt = time.Now().UnixMilli()
	}
	_, err := db.sql.ExecContext(
		ctx,
		`INSERT INTO audit_logs (actor_sub, actor_email, category, action, target, summary, ip, user_agent, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ActorSub,
		entry.ActorEmail,
		entry.Category,
		entry.Action,
		entry.Target,
		entry.Summary,
		entry.IP,
		entry.UserAgent,
		entry.CreatedAt,
	)
	return err
}

// QueryAuditLogs returns filtered audit_logs rows ordered newest-first with cursor pagination.
func (db *DB) QueryAuditLogs(ctx context.Context, filter AuditLogFilter) ([]AuditLogEntry, int64, error) {
	limit := clampLimit(filter.Limit)

	var conds []string
	var args []any

	if filter.Category != "" {
		conds = append(conds, "category = ?")
		args = append(args, filter.Category)
	}
	if filter.Query != "" {
		pat := "%" + escapeLike(filter.Query) + "%"
		conds = append(conds, `(summary LIKE ? ESCAPE '\' OR action LIKE ? ESCAPE '\' OR target LIKE ? ESCAPE '\' OR actor_email LIKE ? ESCAPE '\' OR ip LIKE ? ESCAPE '\')`)
		args = append(args, pat, pat, pat, pat, pat)
	}
	if filter.Cursor > 0 {
		cClause, cArgs, cErr := db.cursorClause(ctx, "audit_logs", filter.Cursor)
		if cErr != nil {
			return nil, 0, cErr
		}
		conds = append(conds, cClause)
		args = append(args, cArgs...)
	}

	query := `SELECT id, actor_sub, actor_email, category, action, target, summary, ip, user_agent, created_at FROM audit_logs`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY created_at DESC, id DESC LIMIT ?"
	args = append(args, limit+1)

	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	items := []AuditLogEntry{}
	for rows.Next() {
		var e AuditLogEntry
		if scanErr := rows.Scan(
			&e.ID,
			&e.ActorSub,
			&e.ActorEmail,
			&e.Category,
			&e.Action,
			&e.Target,
			&e.Summary,
			&e.IP,
			&e.UserAgent,
			&e.CreatedAt,
		); scanErr != nil {
			return nil, 0, scanErr
		}
		items = append(items, e)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, 0, rowsErr
	}
	_ = rows.Close()

	var nextCursor int64
	if len(items) > limit {
		items = items[:limit]
		nextCursor = items[limit-1].ID
	}
	return items, nextCursor, nil
}

// OverviewStats computes KPI counts, recent transitions, recent delivery failures, and traffic buckets since sinceMs.
func (db *DB) OverviewStats(ctx context.Context, sinceMs int64) (OverviewSummary, error) {
	nowMs := time.Now().UnixMilli()
	if sinceMs <= 0 {
		sinceMs = nowMs - defaultWindowSpan
	}

	var summary OverviewSummary
	if err := db.populateOverviewCounts(ctx, sinceMs, &summary); err != nil {
		return OverviewSummary{}, err
	}
	if err := db.populateOverviewHits(ctx, sinceMs, &summary); err != nil {
		return OverviewSummary{}, err
	}

	recentChanges, _, err := db.QueryIPHistory(ctx, "", nil, 10, 0)
	if err != nil {
		return OverviewSummary{}, err
	}
	summary.RecentChanges = recentChanges

	recentErrors, err := db.queryRecentDeliveryErrors(ctx, 10)
	if err != nil {
		return OverviewSummary{}, err
	}
	summary.RecentErrors = recentErrors

	toMs := nowMs
	if toMs <= sinceMs {
		toMs = sinceMs + defaultWindowSpan
	}
	buckets, err := db.queryAccessHistogram(
		ctx,
		sinceMs,
		toMs,
		defaultBuckets,
		[]string{"created_at >= ?", "created_at <= ?"},
		[]any{sinceMs, toMs},
	)
	if err != nil {
		return OverviewSummary{}, err
	}
	summary.TrafficBuckets = buckets

	return summary, nil
}

func (db *DB) populateOverviewCounts(ctx context.Context, sinceMs int64, summary *OverviewSummary) error {
	sinceSec := sinceMs / millisPerSecond

	if err := db.sql.QueryRowContext(
		ctx,
		`SELECT COUNT(*), COALESCE(SUM(CASE WHEN is_alias = 1 THEN 1 ELSE 0 END), 0) FROM who_entries`,
	).Scan(&summary.TotalRecords, &summary.AliasCount); err != nil {
		return err
	}
	if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM ddns_entries`).Scan(&summary.DDNSCount); err != nil {
		return err
	}
	if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM webhook_entries`).Scan(&summary.WebhookCount); err != nil {
		return err
	}
	if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM touch_entries`).Scan(&summary.TouchCount); err != nil {
		return err
	}
	if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM ip_history WHERE created_at >= ?`, sinceSec).Scan(&summary.Changes24h); err != nil {
		return err
	}
	return db.sql.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM delivery_logs WHERE status = 'error' AND created_at >= ?`,
		sinceMs,
	).Scan(&summary.DeliveryErrors24h)
}

func (db *DB) populateOverviewHits(ctx context.Context, sinceMs int64, summary *OverviewSummary) error {
	rows, err := db.sql.QueryContext(
		ctx,
		`SELECT kind, COUNT(*) FROM access_logs WHERE created_at >= ? GROUP BY kind`,
		sinceMs,
	)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var kind string
		var cnt int64
		if scanErr := rows.Scan(&kind, &cnt); scanErr != nil {
			return scanErr
		}
		switch kind {
		case "iam":
			summary.IAMHits24h += cnt
		case "whois":
			summary.WhoisHits24h += cnt
		case "whoami", "whoami_headers":
			summary.WhoamiHits24h += cnt
		}
	}
	return rows.Err()
}

func (db *DB) queryRecentDeliveryErrors(ctx context.Context, limit int) ([]DeliveryLogEntry, error) {
	rows, err := db.sql.QueryContext(
		ctx,
		`SELECT id, COALESCE(history_id, 0), iam, kind, target_id, target, status, http_status, duration_ms, error, created_at
		 FROM delivery_logs
		 WHERE status = 'error'
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []DeliveryLogEntry{}
	for rows.Next() {
		d, scanErr := scanDeliveryLog(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// PruneLogs deletes expired access_logs, audit_logs, and (when > 0) ip_history rows in bounded batches.
func (db *DB) PruneLogs(ctx context.Context, settings Settings) (PruneResult, error) {
	now := time.Now()
	nowMs := now.UnixMilli()
	nowSec := now.Unix()

	var res PruneResult

	if settings.AccessLogRetentionDays > 0 {
		cutoffMs := nowMs - int64(settings.AccessLogRetentionDays)*millisPerDay
		n, err := db.pruneTableBatches(ctx, "access_logs", cutoffMs)
		if err != nil {
			return res, err
		}
		res.AccessDeleted = n
	}

	if settings.AuditLogRetentionDays > 0 {
		cutoffMs := nowMs - int64(settings.AuditLogRetentionDays)*millisPerDay
		n, err := db.pruneTableBatches(ctx, "audit_logs", cutoffMs)
		if err != nil {
			return res, err
		}
		res.AuditDeleted = n
	}

	if settings.IPHistoryRetentionDays > 0 {
		cutoffSec := nowSec - int64(settings.IPHistoryRetentionDays)*secondsPerDay
		n, err := db.pruneTableBatches(ctx, "ip_history", cutoffSec)
		if err != nil {
			return res, err
		}
		res.HistoryDeleted = n

		cutoffMs := nowMs - int64(settings.IPHistoryRetentionDays)*millisPerDay
		if _, err := db.sql.ExecContext(
			ctx,
			`DELETE FROM delivery_logs WHERE history_id IS NULL AND created_at < ?`,
			cutoffMs,
		); err != nil {
			return res, err
		}
	}

	return res, nil
}

func (db *DB) pruneTableBatches(ctx context.Context, table string, cutoff int64) (int64, error) {
	query := "DELETE FROM " + table + " WHERE id IN (SELECT id FROM " + table + " WHERE created_at < ? LIMIT ?)"
	var total int64
	for {
		res, err := db.sql.ExecContext(ctx, query, cutoff, pruneBatchSize)
		if err != nil {
			return total, err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return total, err
		}
		total += affected
		if affected < pruneBatchSize {
			return total, nil
		}
	}
}

func (db *DB) cursorClause(ctx context.Context, table string, cursor int64) (clause string, args []any, err error) {
	var cTime int64
	err = db.sql.QueryRowContext(ctx, "SELECT created_at FROM "+table+" WHERE id = ?", cursor).Scan(&cTime)
	if err == nil {
		return "(created_at < ? OR (created_at = ? AND id < ?))", []any{cTime, cTime, cursor}, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "id < ?", []any{cursor}, nil
	}
	return "", nil, err
}

func scanDeliveryLog(s rowScanner) (DeliveryLogEntry, error) {
	var d DeliveryLogEntry
	if err := s.Scan(
		&d.ID,
		&d.HistoryID,
		&d.IAM,
		&d.Kind,
		&d.TargetID,
		&d.Target,
		&d.Status,
		&d.HTTPStatus,
		&d.DurationMs,
		&d.Error,
		&d.CreatedAt,
	); err != nil {
		return DeliveryLogEntry{}, err
	}
	return d, nil
}

func clampLimit(limit int) int {
	if limit <= 0 {
		return defaultPageLimit
	}
	if limit > maxPageLimit {
		return maxPageLimit
	}
	return limit
}

func clampBuckets(buckets int) int {
	if buckets <= 0 {
		return defaultBuckets
	}
	if buckets > maxBuckets {
		return maxBuckets
	}
	return buckets
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
