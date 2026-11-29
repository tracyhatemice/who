package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"net"
	"strconv"
	"strings"
	"time"
)

const (
	defaultPageLimit  = 50
	maxPageSize       = 200
	maxPageLimit      = 500
	maxTopItems       = 15
	maxFacetItems     = 20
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
	page, err := db.QueryIPHistoryPage(ctx, iam, members, 1, limit, cursor)
	if err != nil {
		return nil, 0, err
	}
	return page.Items, page.NextCursor, nil
}

// QueryIPHistoryPage returns offset- or cursor-paginated ip_history entries hydrated with deliveries alongside totals.
func (db *DB) QueryIPHistoryPage(
	ctx context.Context,
	iam string,
	members []string,
	page, pageSize int,
	cursor int64,
) (IPHistoryPage, error) {
	baseConds, baseArgs := buildIPHistoryConds(iam, members)
	total, err := db.countRows(ctx, "ip_history", baseConds, baseArgs)
	if err != nil {
		return IPHistoryPage{}, err
	}
	bounds := clampPagination(page, pageSize, 0, total)
	if total == 0 {
		return IPHistoryPage{
			Items:      []IPHistoryWithDeliveries{},
			Total:      0,
			Page:       bounds.page,
			PageSize:   bounds.pageSize,
			TotalPages: 0,
		}, nil
	}

	query, args, err := db.preparePagedQuery(
		ctx,
		"ip_history",
		`SELECT id, iam, old_ip, new_ip, source, client_ip, created_at FROM ip_history`,
		baseConds,
		baseArgs,
		bounds,
		cursor,
	)
	if err != nil {
		return IPHistoryPage{}, err
	}

	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return IPHistoryPage{}, err
	}
	defer func() { _ = rows.Close() }()

	items := []IPHistoryWithDeliveries{}
	for rows.Next() {
		var h IPHistoryEntry
		if scanErr := rows.Scan(&h.ID, &h.IAM, &h.OldIP, &h.NewIP, &h.Source, &h.ClientIP, &h.CreatedAt); scanErr != nil {
			return IPHistoryPage{}, scanErr
		}
		items = append(items, IPHistoryWithDeliveries{
			IPHistoryEntry: h,
			Deliveries:     []DeliveryLogEntry{},
		})
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return IPHistoryPage{}, rowsErr
	}
	_ = rows.Close()

	var nextCursor int64
	if len(items) > bounds.pageSize {
		items = items[:bounds.pageSize]
		nextCursor = items[bounds.pageSize-1].ID
	}

	if hydErr := db.hydrateHistoryDeliveries(ctx, items); hydErr != nil {
		return IPHistoryPage{}, hydErr
	}
	return IPHistoryPage{
		Items:      items,
		Total:      total,
		Page:       bounds.page,
		PageSize:   bounds.pageSize,
		TotalPages: bounds.totalPages,
		NextCursor: nextCursor,
	}, nil
}

func buildIPHistoryConds(iam string, members []string) (conds []string, args []any) {
	if len(members) > 0 {
		placeholders := make([]string, len(members))
		for i, m := range members {
			placeholders[i] = "?"
			args = append(args, m)
		}
		conds = append(conds, "iam IN ("+strings.Join(placeholders, ",")+")")
		return conds, args
	}
	if iam != "" {
		conds = append(conds, "iam = ?")
		args = append(args, iam)
	}
	return conds, args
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

// QueryAccessLogs returns filtered access log items with offset or keyset pagination,
// a time-bucketed histogram, and optional Top breakdowns and autocomplete facets.
//
//nolint:gocritic // hugeParam: value semantics match storage API contract.
func (db *DB) QueryAccessLogs(ctx context.Context, filter AccessLogFilter) (AccessLogPage, error) {
	buckets := clampBuckets(filter.Buckets)
	baseConds, baseArgs := buildAccessFilterConds(&filter)

	total, err := db.countRows(ctx, "access_logs", baseConds, baseArgs)
	if err != nil {
		return AccessLogPage{}, err
	}
	bounds := clampPagination(filter.Page, filter.PageSize, filter.Limit, total)

	hist, err := db.queryAccessHistogram(ctx, filter.FromMs, filter.ToMs, buckets, baseConds, baseArgs)
	if err != nil {
		return AccessLogPage{}, err
	}

	page := AccessLogPage{
		Items:      []AccessLogEntry{},
		Total:      total,
		Page:       bounds.page,
		PageSize:   bounds.pageSize,
		TotalPages: bounds.totalPages,
		Histogram:  hist,
	}

	if strings.EqualFold(strings.TrimSpace(filter.View), "top") {
		top, topErr := db.queryAccessTop(ctx, total, baseConds, baseArgs)
		if topErr != nil {
			return AccessLogPage{}, topErr
		}
		page.Top = top
	} else if total > 0 {
		items, nextCursor, fetchErr := db.fetchAccessLogItems(ctx, baseConds, baseArgs, bounds, filter.Cursor)
		if fetchErr != nil {
			return AccessLogPage{}, fetchErr
		}
		page.Items = items
		page.NextCursor = nextCursor
	}

	if filter.IncludeFacets {
		facets, facetErr := db.queryAccessFacets(ctx, filter.FromMs, filter.ToMs)
		if facetErr != nil {
			return AccessLogPage{}, facetErr
		}
		page.Facets = facets
	}

	return page, nil
}

func (db *DB) fetchAccessLogItems(
	ctx context.Context,
	baseConds []string,
	baseArgs []any,
	bounds pageBounds,
	cursor int64,
) ([]AccessLogEntry, int64, error) {
	query, args, err := db.preparePagedQuery(
		ctx,
		"access_logs",
		`SELECT id, kind, method, path, iam, client_ip, result_ip, status_code, changed, duration_us, user_agent, created_at FROM access_logs`,
		baseConds,
		baseArgs,
		bounds,
		cursor,
	)
	if err != nil {
		return nil, 0, err
	}

	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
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
			return nil, 0, scanErr
		}
		e.Changed = changedInt != 0
		items = append(items, e)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, 0, rowsErr
	}
	_ = rows.Close()

	var nextCursor int64
	if len(items) > bounds.pageSize {
		items = items[:bounds.pageSize]
		nextCursor = items[bounds.pageSize-1].ID
	}
	return items, nextCursor, nil
}

func buildAccessFilterConds(f *AccessLogFilter) (conds []string, args []any) {
	conds, args = buildTimeConds(f.FromMs, f.ToMs)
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
	appendAccessChangedCond(&conds, f.Changed, f.ChangedOnly)
	if f.ErrorsOnly {
		conds = append(conds, "status_code >= 400")
	}
	appendOrGroup(&conds, &args, f.Endpoints, buildEndpointCond)
	appendExactOrGroup(&conds, &args, "iam", f.IAMs, false)
	appendExactOrGroup(&conds, &args, "method", f.Methods, true)
	appendOrGroup(&conds, &args, f.Statuses, buildStatusCond)
	appendOrGroup(&conds, &args, f.IPs, buildAccessIPCond)
	appendOrGroup(&conds, &args, f.UserAgents, buildUserAgentCond)
	if f.Query != "" {
		pat := "%" + escapeLike(f.Query) + "%"
		conds = append(conds, `(iam LIKE ? ESCAPE '\' OR client_ip LIKE ? ESCAPE '\' OR result_ip LIKE ? ESCAPE '\' OR path LIKE ? ESCAPE '\' OR user_agent LIKE ? ESCAPE '\')`)
		args = append(args, pat, pat, pat, pat, pat)
	}
	return conds, args
}

func appendAccessChangedCond(conds *[]string, changed *bool, changedOnly bool) {
	if changed != nil {
		if *changed {
			*conds = append(*conds, "changed = 1")
		} else {
			*conds = append(*conds, "changed = 0")
		}
		return
	}
	if changedOnly {
		*conds = append(*conds, "changed = 1")
	}
}

func buildEndpointCond(raw string) (clause string, args []any, ok bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil, false
	}
	switch strings.ToLower(v) {
	case "iam", "/iam":
		return "kind = ?", []any{"iam"}, true
	case "whois", "/whois":
		return "kind = ?", []any{"whois"}, true
	case "whoami", "/whoami":
		return "kind = ?", []any{"whoami"}, true
	case "whoami_headers", "/whoami/headers", "whoami/headers":
		return "kind = ?", []any{"whoami_headers"}, true
	default:
		return `path LIKE ? ESCAPE '\'`, []any{"%" + escapeLike(v) + "%"}, true
	}
}

func buildStatusCond(raw string) (clause string, args []any, ok bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "", nil, false
	}
	if s == "error" || s == "errors" {
		return "status_code >= 400", nil, true
	}
	if len(s) == 3 && s[0] >= '1' && s[0] <= '5' && s[1:] == "xx" {
		base := int(s[0]-'0') * 100
		return "status_code BETWEEN ? AND ?", []any{base, base + 99}, true
	}
	if code, err := strconv.Atoi(s); err == nil && code > 0 {
		return "status_code = ?", []any{code}, true
	}
	return "1 = 0", nil, true
}

func buildAccessIPCond(raw string) (clause string, args []any, ok bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil, false
	}
	if parsed := net.ParseIP(v); parsed != nil {
		canon := parsed.String()
		if canon != v {
			return "(client_ip = ? OR client_ip = ? OR result_ip = ? OR result_ip = ?)", []any{v, canon, v, canon}, true
		}
		return "(client_ip = ? OR result_ip = ?)", []any{v, v}, true
	}
	pat := "%" + escapeLike(v) + "%"
	return `(client_ip LIKE ? ESCAPE '\' OR result_ip LIKE ? ESCAPE '\')`, []any{pat, pat}, true
}

func buildUserAgentCond(raw string) (clause string, args []any, ok bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil, false
	}
	pat := "%" + escapeLike(strings.ToLower(v)) + "%"
	return `LOWER(user_agent) LIKE ? ESCAPE '\'`, []any{pat}, true
}

func (db *DB) queryAccessTop(ctx context.Context, total int64, baseConds []string, baseArgs []any) (*TopBreakdown, error) {
	specs := []topGroupSpec{
		{
			groupKey:  "endpoints",
			selectCol: "kind",
			nonEmpty:  "kind != ''",
			filterKey: "endpoint",
			labelFn:   accessEndpointLabel,
		},
		{
			groupKey:  "iams",
			selectCol: "iam",
			nonEmpty:  "iam != ''",
			filterKey: "iam",
		},
		{
			groupKey:  "clientIps",
			selectCol: "client_ip",
			nonEmpty:  "client_ip != ''",
			filterKey: "ip",
		},
		{
			groupKey:  "statuses",
			selectCol: "CAST(status_code AS TEXT)",
			groupCol:  "status_code",
			orderCol:  "status_code",
			filterKey: "status",
		},
		{
			groupKey:  "userAgents",
			selectCol: "user_agent",
			nonEmpty:  "user_agent != ''",
			filterKey: "user-agent",
		},
	}
	return db.queryTopGroups(ctx, "access_logs", total, baseConds, baseArgs, specs)
}

func accessEndpointLabel(kind string) string {
	switch kind {
	case "iam":
		return "/iam"
	case "whois":
		return "/whois"
	case "whoami":
		return "/whoami"
	case "whoami_headers":
		return "/whoami/headers"
	default:
		return kind
	}
}

func (db *DB) queryAccessFacets(ctx context.Context, fromMs, toMs int64) (map[string][]string, error) {
	timeConds, timeArgs := buildTimeConds(fromMs, toMs)
	specs := []facetSpec{
		{key: "iam", selectCol: "iam", groupCol: "iam", nonEmpty: "iam != ''"},
		{key: "method", selectCol: "method", groupCol: "method", nonEmpty: "method != ''"},
		{key: "status", selectCol: "CAST(status_code AS TEXT)", groupCol: "status_code", orderCol: "status_code"},
		{key: "user-agent", selectCol: "user_agent", groupCol: "user_agent", nonEmpty: "user_agent != ''"},
	}

	facets, err := db.queryFacetSpecs(ctx, "access_logs", timeConds, timeArgs, specs)
	if err != nil {
		return nil, err
	}
	ips, err := db.queryAccessIPFacets(ctx, timeConds, timeArgs)
	if err != nil {
		return nil, err
	}
	facets["ip"] = ips
	return facets, nil
}

func (db *DB) queryAccessIPFacets(ctx context.Context, timeConds []string, timeArgs []any) ([]string, error) {
	clientConds := append(append([]string{}, timeConds...), "client_ip != ''")
	resultConds := append(append([]string{}, timeConds...), "result_ip != ''")

	query := `SELECT ip_val, SUM(c) AS total_c FROM (
		SELECT client_ip AS ip_val, COUNT(*) AS c FROM access_logs WHERE ` + strings.Join(clientConds, " AND ") + ` GROUP BY client_ip
		UNION ALL
		SELECT result_ip AS ip_val, COUNT(*) AS c FROM access_logs WHERE ` + strings.Join(resultConds, " AND ") + ` GROUP BY result_ip
	)
	GROUP BY ip_val
	ORDER BY total_c DESC, ip_val ASC
	LIMIT ?`

	args := make([]any, 0, len(timeArgs)*2+1)
	args = append(args, timeArgs...)
	args = append(args, timeArgs...)
	args = append(args, maxFacetItems)

	return db.queryFacetStrings(ctx, query, args)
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
//
//nolint:gocritic // hugeParam: value semantics match storage API contract.
func (db *DB) QueryAuditLogs(ctx context.Context, filter AuditLogFilter) ([]AuditLogEntry, int64, error) {
	page, err := db.QueryAuditLogsPage(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	return page.Items, page.NextCursor, nil
}

// QueryAuditLogsPage returns filtered audit_logs rows with offset or keyset pagination,
// total counts, and optional Top breakdowns and autocomplete facets.
//
//nolint:gocritic // hugeParam: value semantics match storage API contract.
func (db *DB) QueryAuditLogsPage(ctx context.Context, filter AuditLogFilter) (AuditLogPage, error) {
	baseConds, baseArgs := buildAuditFilterConds(&filter)

	total, err := db.countRows(ctx, "audit_logs", baseConds, baseArgs)
	if err != nil {
		return AuditLogPage{}, err
	}
	bounds := clampPagination(filter.Page, filter.PageSize, filter.Limit, total)

	page := AuditLogPage{
		Items:      []AuditLogEntry{},
		Total:      total,
		Page:       bounds.page,
		PageSize:   bounds.pageSize,
		TotalPages: bounds.totalPages,
	}

	if strings.EqualFold(strings.TrimSpace(filter.View), "top") {
		top, topErr := db.queryAuditTop(ctx, total, baseConds, baseArgs)
		if topErr != nil {
			return AuditLogPage{}, topErr
		}
		page.Top = top
	} else if total > 0 {
		items, nextCursor, fetchErr := db.fetchAuditLogItems(ctx, baseConds, baseArgs, bounds, filter.Cursor)
		if fetchErr != nil {
			return AuditLogPage{}, fetchErr
		}
		page.Items = items
		page.NextCursor = nextCursor
	}

	if filter.IncludeFacets {
		facets, facetErr := db.queryAuditFacets(ctx, filter.FromMs, filter.ToMs)
		if facetErr != nil {
			return AuditLogPage{}, facetErr
		}
		page.Facets = facets
	}

	return page, nil
}

func (db *DB) fetchAuditLogItems(
	ctx context.Context,
	baseConds []string,
	baseArgs []any,
	bounds pageBounds,
	cursor int64,
) ([]AuditLogEntry, int64, error) {
	query, args, err := db.preparePagedQuery(
		ctx,
		"audit_logs",
		`SELECT id, actor_sub, actor_email, category, action, target, summary, ip, user_agent, created_at FROM audit_logs`,
		baseConds,
		baseArgs,
		bounds,
		cursor,
	)
	if err != nil {
		return nil, 0, err
	}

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
	if len(items) > bounds.pageSize {
		items = items[:bounds.pageSize]
		nextCursor = items[bounds.pageSize-1].ID
	}
	return items, nextCursor, nil
}

func buildAuditFilterConds(f *AuditLogFilter) (conds []string, args []any) {
	conds, args = buildTimeConds(f.FromMs, f.ToMs)
	if f.Category != "" {
		conds = append(conds, "category = ?")
		args = append(args, f.Category)
	}
	appendExactOrGroup(&conds, &args, "category", f.Categories, false)
	appendExactOrGroup(&conds, &args, "action", f.Actions, false)
	appendOrGroup(&conds, &args, f.Actors, buildAuditActorCond)
	appendExactOrGroup(&conds, &args, "target", f.Targets, false)
	appendOrGroup(&conds, &args, f.IPs, buildAuditIPCond)
	if f.Query != "" {
		pat := "%" + escapeLike(f.Query) + "%"
		conds = append(conds, `(summary LIKE ? ESCAPE '\' OR action LIKE ? ESCAPE '\' OR target LIKE ? ESCAPE '\' OR actor_email LIKE ? ESCAPE '\' OR actor_sub LIKE ? ESCAPE '\' OR ip LIKE ? ESCAPE '\')`)
		args = append(args, pat, pat, pat, pat, pat, pat)
	}
	return conds, args
}

func buildAuditActorCond(raw string) (clause string, args []any, ok bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil, false
	}
	if strings.EqualFold(v, "system") {
		return "((actor_email = '' AND actor_sub = '') OR LOWER(actor_email) = 'system' OR LOWER(actor_sub) = 'system')", nil, true
	}
	return "(LOWER(actor_email) = LOWER(?) OR actor_sub = ?)", []any{v, v}, true
}

func buildAuditIPCond(raw string) (clause string, args []any, ok bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil, false
	}
	if parsed := net.ParseIP(v); parsed != nil {
		canon := parsed.String()
		if canon != v {
			return "(ip = ? OR ip = ?)", []any{v, canon}, true
		}
		return "ip = ?", []any{v}, true
	}
	return `ip LIKE ? ESCAPE '\'`, []any{"%" + escapeLike(v) + "%"}, true
}

func (db *DB) queryAuditTop(ctx context.Context, total int64, baseConds []string, baseArgs []any) (*TopBreakdown, error) {
	specs := []topGroupSpec{
		{
			groupKey:  "categories",
			selectCol: "category",
			nonEmpty:  "category != ''",
			filterKey: "category",
		},
		{
			groupKey:  "actions",
			selectCol: "action",
			nonEmpty:  "action != ''",
			filterKey: "action",
		},
		{
			groupKey:  "actors",
			selectCol: "COALESCE(NULLIF(actor_email, ''), NULLIF(actor_sub, ''), 'system')",
			groupCol:  "val",
			orderCol:  "val",
			filterKey: "actor",
		},
		{
			groupKey:  "targets",
			selectCol: "target",
			nonEmpty:  "target != ''",
			filterKey: "target",
		},
		{
			groupKey:  "ips",
			selectCol: "ip",
			nonEmpty:  "ip != ''",
			filterKey: "ip",
		},
	}
	return db.queryTopGroups(ctx, "audit_logs", total, baseConds, baseArgs, specs)
}

func (db *DB) queryAuditFacets(ctx context.Context, fromMs, toMs int64) (map[string][]string, error) {
	timeConds, timeArgs := buildTimeConds(fromMs, toMs)
	specs := []facetSpec{
		{key: "action", selectCol: "action", groupCol: "action", nonEmpty: "action != ''"},
		{key: "actor", selectCol: "COALESCE(NULLIF(actor_email, ''), NULLIF(actor_sub, ''), 'system')", groupCol: "val", orderCol: "val"},
		{key: "target", selectCol: "target", groupCol: "target", nonEmpty: "target != ''"},
		{key: "ip", selectCol: "ip", groupCol: "ip", nonEmpty: "ip != ''"},
	}
	return db.queryFacetSpecs(ctx, "audit_logs", timeConds, timeArgs, specs)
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

type pageBounds struct {
	page       int
	pageSize   int
	totalPages int
	offset     int
}

type topGroupSpec struct {
	groupKey  string
	selectCol string
	groupCol  string
	orderCol  string
	nonEmpty  string
	filterKey string
	labelFn   func(string) string
}

type facetSpec struct {
	key       string
	selectCol string
	groupCol  string
	orderCol  string
	nonEmpty  string
}

func (db *DB) countRows(ctx context.Context, table string, conds []string, args []any) (int64, error) {
	query := "SELECT COUNT(*) FROM " + table
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	var total int64
	err := db.sql.QueryRowContext(ctx, query, args...).Scan(&total)
	return total, err
}

func (db *DB) preparePagedQuery(
	ctx context.Context,
	table, baseSelect string,
	baseConds []string,
	baseArgs []any,
	bounds pageBounds,
	cursor int64,
) (query string, args []any, err error) {
	conds := append([]string{}, baseConds...)
	args = append([]any{}, baseArgs...)
	if cursor > 0 {
		cClause, cArgs, cErr := db.cursorClause(ctx, table, cursor)
		if cErr != nil {
			return "", nil, cErr
		}
		conds = append(conds, cClause)
		args = append(args, cArgs...)
	}

	query = baseSelect
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY created_at DESC, id DESC LIMIT ?"
	args = append(args, bounds.pageSize+1)
	if cursor <= 0 && bounds.offset > 0 {
		query += " OFFSET ?"
		args = append(args, bounds.offset)
	}
	return query, args, nil
}

func (db *DB) queryTopGroups(
	ctx context.Context,
	table string,
	total int64,
	baseConds []string,
	baseArgs []any,
	specs []topGroupSpec,
) (*TopBreakdown, error) {
	groups := make(map[string][]TopItem, len(specs))
	for i := range specs {
		groups[specs[i].groupKey] = []TopItem{}
	}
	if total <= 0 {
		return &TopBreakdown{Total: 0, Groups: groups}, nil
	}

	for i := range specs {
		items, err := db.queryOneTopGroup(ctx, table, total, baseConds, baseArgs, &specs[i])
		if err != nil {
			return nil, err
		}
		groups[specs[i].groupKey] = items
	}
	return &TopBreakdown{
		Total:  total,
		Groups: groups,
	}, nil
}

func (db *DB) queryOneTopGroup(
	ctx context.Context,
	table string,
	total int64,
	baseConds []string,
	baseArgs []any,
	spec *topGroupSpec,
) ([]TopItem, error) {
	conds := append([]string{}, baseConds...)
	if spec.nonEmpty != "" {
		conds = append(conds, spec.nonEmpty)
	}
	groupBy := spec.groupCol
	if groupBy == "" {
		groupBy = spec.selectCol
	}
	orderBy := spec.orderCol
	if orderBy == "" {
		orderBy = groupBy
	}

	query := "SELECT " + spec.selectCol + " AS val, COUNT(*) AS c FROM " + table
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " GROUP BY " + groupBy + " ORDER BY c DESC, " + orderBy + " ASC LIMIT ?"

	args := append([]any{}, baseArgs...)
	args = append(args, maxTopItems)

	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	items := []TopItem{}
	for rows.Next() {
		var val string
		var cnt int64
		if scanErr := rows.Scan(&val, &cnt); scanErr != nil {
			return nil, scanErr
		}
		var label string
		if spec.labelFn != nil {
			label = spec.labelFn(val)
		}
		items = append(items, TopItem{
			Value:       val,
			Label:       label,
			FilterKey:   spec.filterKey,
			FilterValue: val,
			Count:       cnt,
			Percent:     roundPercent(cnt, total),
		})
	}
	return items, rows.Err()
}

func (db *DB) queryFacetSpecs(
	ctx context.Context,
	table string,
	timeConds []string,
	timeArgs []any,
	specs []facetSpec,
) (map[string][]string, error) {
	facets := make(map[string][]string, len(specs)+1)
	for i := range specs {
		spec := &specs[i]
		conds := append([]string{}, timeConds...)
		if spec.nonEmpty != "" {
			conds = append(conds, spec.nonEmpty)
		}
		groupBy := spec.groupCol
		if groupBy == "" {
			groupBy = spec.selectCol
		}
		orderBy := spec.orderCol
		if orderBy == "" {
			orderBy = groupBy
		}

		query := "SELECT " + spec.selectCol + " AS val, COUNT(*) AS c FROM " + table
		if len(conds) > 0 {
			query += " WHERE " + strings.Join(conds, " AND ")
		}
		query += " GROUP BY " + groupBy + " ORDER BY c DESC, " + orderBy + " ASC LIMIT ?"

		args := append([]any{}, timeArgs...)
		args = append(args, maxFacetItems)
		vals, err := db.queryFacetStrings(ctx, query, args)
		if err != nil {
			return nil, err
		}
		facets[spec.key] = vals
	}
	return facets, nil
}

func (db *DB) queryFacetStrings(ctx context.Context, query string, args []any) ([]string, error) {
	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []string{}
	for rows.Next() {
		var val string
		var cnt int64
		if scanErr := rows.Scan(&val, &cnt); scanErr != nil {
			return nil, scanErr
		}
		out = append(out, val)
	}
	return out, rows.Err()
}

func buildTimeConds(fromMs, toMs int64) (conds []string, args []any) {
	if fromMs > 0 {
		conds = append(conds, "created_at >= ?")
		args = append(args, fromMs)
	}
	if toMs > 0 {
		conds = append(conds, "created_at <= ?")
		args = append(args, toMs)
	}
	return conds, args
}

func appendOrGroup(conds *[]string, args *[]any, values []string, fn func(string) (string, []any, bool)) {
	var parts []string
	for _, raw := range values {
		clause, cArgs, ok := fn(raw)
		if !ok {
			continue
		}
		parts = append(parts, clause)
		*args = append(*args, cArgs...)
	}
	if len(parts) == 1 {
		*conds = append(*conds, parts[0])
	} else if len(parts) > 1 {
		*conds = append(*conds, "("+strings.Join(parts, " OR ")+")")
	}
}

func appendExactOrGroup(conds *[]string, args *[]any, column string, values []string, upper bool) {
	var clean []string
	for _, raw := range values {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if upper {
			v = strings.ToUpper(v)
		}
		clean = append(clean, v)
	}
	if len(clean) == 0 {
		return
	}
	if len(clean) == 1 {
		*conds = append(*conds, column+" = ?")
		*args = append(*args, clean[0])
		return
	}
	placeholders := make([]string, len(clean))
	for i, v := range clean {
		placeholders[i] = "?"
		*args = append(*args, v)
	}
	*conds = append(*conds, column+" IN ("+strings.Join(placeholders, ",")+")")
}

func resolvePageSize(page, pageSize, limit int) int {
	if pageSize > 0 {
		if pageSize > maxPageSize {
			return maxPageSize
		}
		return pageSize
	}
	if limit > 0 {
		if page > 0 && limit > maxPageSize {
			return maxPageSize
		}
		if limit > maxPageLimit {
			return maxPageLimit
		}
		return limit
	}
	return defaultPageLimit
}

func clampPagination(page, pageSize, limit int, total int64) pageBounds {
	effSize := resolvePageSize(page, pageSize, limit)
	if total <= 0 {
		return pageBounds{
			page:       1,
			pageSize:   effSize,
			totalPages: 0,
			offset:     0,
		}
	}
	totalPages := int((total + int64(effSize) - 1) / int64(effSize))
	effPage := page
	if effPage < 1 {
		effPage = 1
	} else if effPage > totalPages {
		effPage = totalPages
	}
	return pageBounds{
		page:       effPage,
		pageSize:   effSize,
		totalPages: totalPages,
		offset:     (effPage - 1) * effSize,
	}
}

func roundPercent(count, total int64) float64 {
	if total <= 0 {
		return 0
	}
	const percentScale = 1000
	const decimalScale = 10
	return math.Round(float64(count)*percentScale/float64(total)) / decimalScale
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
