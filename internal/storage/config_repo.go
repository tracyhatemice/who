package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/tracyhatemice/who/ddns"
)

const (
	defaultDDNSProvider  = "route53"
	defaultDDNSTTL       = 300
	defaultWebhookMethod = "POST"
)

// ListWhoRecords returns all persisted who_entries ordered by iam ascending.
func (db *DB) ListWhoRecords(ctx context.Context) ([]WhoRecord, error) {
	rows, err := db.sql.QueryContext(
		ctx,
		`SELECT iam, ip, is_alias, alias_json, token_hash, last_update, created_at, updated_at FROM who_entries ORDER BY iam ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []WhoRecord{}
	for rows.Next() {
		rec, scanErr := scanWhoRecord(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// GetWhoRecord fetches a single persisted who_entries row by iam.
func (db *DB) GetWhoRecord(ctx context.Context, iam string) (WhoRecord, error) {
	row := db.sql.QueryRowContext(
		ctx,
		`SELECT iam, ip, is_alias, alias_json, token_hash, last_update, created_at, updated_at FROM who_entries WHERE iam = ?`,
		iam,
	)
	rec, err := scanWhoRecord(row)
	if err != nil {
		return WhoRecord{}, notFoundIfNoRows(err)
	}
	return rec, nil
}

// UpsertWhoRecord creates or updates a who_entries record, preserving existing token_hash when rec.TokenHash is empty.
//
//nolint:gocritic // hugeParam: value semantics match storage API contract.
func (db *DB) UpsertWhoRecord(ctx context.Context, rec WhoRecord) error {
	if rec.IAM == "" {
		return errors.New("storage: iam must not be empty")
	}

	isAlias := rec.IsAlias || len(rec.Alias) > 0
	aliasSlice := rec.Alias
	if !isAlias || aliasSlice == nil {
		aliasSlice = []string{}
	}
	aliasBytes, err := json.Marshal(aliasSlice)
	if err != nil {
		return fmt.Errorf("storage: marshal alias: %w", err)
	}

	ip := rec.IP
	if isAlias {
		ip = ""
	}

	now := time.Now().Unix()
	createdAt := rec.CreatedAt
	if createdAt <= 0 {
		createdAt = now
	}
	lastUpdate := rec.LastUpdate
	if !isAlias && ip != "" && lastUpdate <= 0 {
		lastUpdate = now
	}
	if isAlias {
		lastUpdate = 0
	}

	_, err = db.sql.ExecContext(
		ctx,
		`INSERT INTO who_entries (iam, ip, is_alias, alias_json, token_hash, last_update, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(iam) DO UPDATE SET
			ip = excluded.ip,
			is_alias = excluded.is_alias,
			alias_json = excluded.alias_json,
			token_hash = CASE WHEN excluded.token_hash != '' THEN excluded.token_hash ELSE who_entries.token_hash END,
			last_update = CASE
				WHEN excluded.is_alias = 1 THEN 0
				WHEN ? > 0 THEN ?
				WHEN excluded.ip != who_entries.ip AND excluded.ip != '' THEN ?
				ELSE who_entries.last_update
			END,
			updated_at = excluded.updated_at`,
		rec.IAM,
		ip,
		boolToInt(isAlias),
		string(aliasBytes),
		rec.TokenHash,
		lastUpdate,
		createdAt,
		now,
		rec.LastUpdate,
		rec.LastUpdate,
		now,
	)
	return err
}

// UpdateWhoIP updates ip and last_update on an existing non-alias who_entries record.
func (db *DB) UpdateWhoIP(ctx context.Context, iam, ip string, lastUpdate int64) error {
	now := time.Now().Unix()
	if lastUpdate <= 0 {
		lastUpdate = now
	}
	res, err := db.sql.ExecContext(
		ctx,
		`UPDATE who_entries SET ip = ?, last_update = ?, updated_at = ? WHERE iam = ? AND is_alias = 0`,
		ip,
		lastUpdate,
		now,
		iam,
	)
	if err != nil {
		return err
	}
	return ensureRowsAffected(res)
}

// SetWhoTokenHash sets or clears (when tokenHash is empty) the SHA-256 update token hash for iam.
func (db *DB) SetWhoTokenHash(ctx context.Context, iam, tokenHash string) error {
	res, err := db.sql.ExecContext(
		ctx,
		`UPDATE who_entries SET token_hash = ?, updated_at = ? WHERE iam = ?`,
		tokenHash,
		time.Now().Unix(),
		iam,
	)
	if err != nil {
		return err
	}
	return ensureRowsAffected(res)
}

// DeleteWhoRecord deletes a who_entries record by iam.
func (db *DB) DeleteWhoRecord(ctx context.Context, iam string) error {
	res, err := db.sql.ExecContext(ctx, `DELETE FROM who_entries WHERE iam = ?`, iam)
	if err != nil {
		return err
	}
	return ensureRowsAffected(res)
}

const ddnsSecretSelectSQL = `
SELECT s.id, s.name, s.provider, s.credentials_json, COUNT(d.id) AS usage_count, s.created_at, s.updated_at
FROM ddns_secrets s
LEFT JOIN ddns_entries d ON d.secret_id = s.id
`

// ListDDNSSecrets returns all ddns_secrets ordered by name ascending with live DDNS usage counts.
func (db *DB) ListDDNSSecrets(ctx context.Context) ([]DDNSSecret, error) {
	rows, err := db.sql.QueryContext(ctx, ddnsSecretSelectSQL+`GROUP BY s.id ORDER BY s.name ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []DDNSSecret{}
	for rows.Next() {
		sec, scanErr := scanDDNSSecret(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, sec)
	}
	return out, rows.Err()
}

// GetDDNSSecret fetches a single ddns_secrets row by id including its DDNS usage count.
func (db *DB) GetDDNSSecret(ctx context.Context, id int64) (DDNSSecret, error) {
	row := db.sql.QueryRowContext(ctx, ddnsSecretSelectSQL+`WHERE s.id = ? GROUP BY s.id`, id)
	sec, err := scanDDNSSecret(row)
	if err != nil {
		return DDNSSecret{}, notFoundIfNoRows(err)
	}
	return sec, nil
}

// GetDDNSSecretByName fetches a single ddns_secrets row by unique name including its DDNS usage count.
func (db *DB) GetDDNSSecretByName(ctx context.Context, name string) (DDNSSecret, error) {
	row := db.sql.QueryRowContext(ctx, ddnsSecretSelectSQL+`WHERE s.name = ? GROUP BY s.id`, name)
	sec, err := scanDDNSSecret(row)
	if err != nil {
		return DDNSSecret{}, notFoundIfNoRows(err)
	}
	return sec, nil
}

// CreateDDNSSecret inserts a new ddns_secrets row and returns the stored secret with generated ID.
func (db *DB) CreateDDNSSecret(ctx context.Context, sec DDNSSecret) (DDNSSecret, error) {
	if sec.Provider == "" {
		sec.Provider = defaultDDNSProvider
	}
	cleanCreds := stripMaskedCredentials(sec.Credentials)
	credBytes, err := json.Marshal(cleanCreds)
	if err != nil {
		return DDNSSecret{}, fmt.Errorf("storage: marshal credentials: %w", err)
	}

	now := time.Now().Unix()
	sec.Credentials = cleanCreds
	sec.UsageCount = 0
	sec.CreatedAt = now
	sec.UpdatedAt = now

	res, err := db.sql.ExecContext(
		ctx,
		`INSERT INTO ddns_secrets (name, provider, credentials_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		sec.Name,
		sec.Provider,
		string(credBytes),
		sec.CreatedAt,
		sec.UpdatedAt,
	)
	if err != nil {
		return DDNSSecret{}, mapUniqueConstraintErr(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return DDNSSecret{}, err
	}
	sec.ID = id
	return sec, nil
}

// UpdateDDNSSecret updates a ddns_secrets row, preserving existing secret credential values when incoming values are empty or SecretMask.
func (db *DB) UpdateDDNSSecret(ctx context.Context, sec DDNSSecret) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var existingProvider, existingJSON string
	err = tx.QueryRowContext(
		ctx,
		`SELECT provider, credentials_json FROM ddns_secrets WHERE id = ?`,
		sec.ID,
	).Scan(&existingProvider, &existingJSON)
	if err != nil {
		return notFoundIfNoRows(err)
	}
	if sec.Provider != "" && sec.Provider != existingProvider {
		return ErrProviderMismatch
	}

	merged, err := mergeSecretCredentials(existingProvider, existingJSON, sec.Credentials)
	if err != nil {
		return err
	}
	credBytes, err := json.Marshal(merged)
	if err != nil {
		return fmt.Errorf("storage: marshal credentials: %w", err)
	}

	if _, execErr := tx.ExecContext(
		ctx,
		`UPDATE ddns_secrets SET name = ?, credentials_json = ?, updated_at = ? WHERE id = ?`,
		sec.Name,
		string(credBytes),
		time.Now().Unix(),
		sec.ID,
	); execErr != nil {
		return mapUniqueConstraintErr(execErr)
	}
	return tx.Commit()
}

// DeleteDDNSSecret deletes a ddns_secrets row by id, returning ErrSecretInUse when referenced by ddns_entries.
func (db *DB) DeleteDDNSSecret(ctx context.Context, id int64) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var count int
	var exists int
	if scanErr := tx.QueryRowContext(
		ctx,
		`SELECT EXISTS(SELECT 1 FROM ddns_secrets WHERE id = ?), (SELECT COUNT(1) FROM ddns_entries WHERE secret_id = ?)`,
		id,
		id,
	).Scan(&exists, &count); scanErr != nil {
		return scanErr
	}
	if exists == 0 {
		return ErrNotFound
	}
	if count > 0 {
		return ErrSecretInUse
	}

	if _, execErr := tx.ExecContext(ctx, `DELETE FROM ddns_secrets WHERE id = ?`, id); execErr != nil {
		return execErr
	}
	return tx.Commit()
}

const ddnsRecordSelectSQL = `
SELECT d.id, d.iam, d.provider, d.secret_id, s.name, s.credentials_json, d.domain, d.ip_version, d.zone_id, d.ttl, d.enabled, d.created_at, d.updated_at
FROM ddns_entries d
JOIN ddns_secrets s ON s.id = d.secret_id
`

// ListDDNSRecords returns all ddns_entries joined with ddns_secrets ordered by id ascending.
func (db *DB) ListDDNSRecords(ctx context.Context) ([]DDNSRecord, error) {
	rows, err := db.sql.QueryContext(ctx, ddnsRecordSelectSQL+`ORDER BY d.id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []DDNSRecord{}
	for rows.Next() {
		rec, scanErr := scanDDNSRecord(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// GetDDNSRecord fetches a single ddns_entries record joined with ddns_secrets by id.
func (db *DB) GetDDNSRecord(ctx context.Context, id int64) (DDNSRecord, error) {
	row := db.sql.QueryRowContext(ctx, ddnsRecordSelectSQL+`WHERE d.id = ?`, id)
	rec, err := scanDDNSRecord(row)
	if err != nil {
		return DDNSRecord{}, notFoundIfNoRows(err)
	}
	return rec, nil
}

// CreateDDNSRecord inserts a new ddns_entries row after verifying secret_id exists and matches provider.
//
//nolint:gocritic // hugeParam: value semantics match storage API contract.
func (db *DB) CreateDDNSRecord(ctx context.Context, rec DDNSRecord) (DDNSRecord, error) {
	if rec.Provider == "" {
		rec.Provider = defaultDDNSProvider
	}
	if rec.TTL <= 0 {
		rec.TTL = defaultDDNSTTL
	}

	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return DDNSRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	secName, creds, err := verifySecretProviderTx(ctx, tx, rec.SecretID, rec.Provider)
	if err != nil {
		return DDNSRecord{}, err
	}

	now := time.Now().Unix()
	rec.SecretName = secName
	rec.Credentials = creds
	rec.CreatedAt = now
	rec.UpdatedAt = now

	res, err := tx.ExecContext(
		ctx,
		`INSERT INTO ddns_entries (iam, provider, secret_id, domain, ip_version, zone_id, ttl, enabled, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.IAM,
		rec.Provider,
		rec.SecretID,
		rec.Domain,
		rec.IPVersion,
		rec.ZoneID,
		rec.TTL,
		boolToInt(rec.Enabled),
		rec.CreatedAt,
		rec.UpdatedAt,
	)
	if err != nil {
		return DDNSRecord{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return DDNSRecord{}, err
	}
	if commitErr := tx.Commit(); commitErr != nil {
		return DDNSRecord{}, commitErr
	}
	rec.ID = id
	return rec, nil
}

// UpdateDDNSRecord updates a ddns_entries row after verifying secret_id exists and matches provider.
//
//nolint:gocritic // hugeParam: value semantics match storage API contract.
func (db *DB) UpdateDDNSRecord(ctx context.Context, rec DDNSRecord) error {
	if rec.Provider == "" {
		rec.Provider = defaultDDNSProvider
	}
	if rec.TTL <= 0 {
		rec.TTL = defaultDDNSTTL
	}

	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if scanErr := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ddns_entries WHERE id = ?)`, rec.ID).Scan(&exists); scanErr != nil {
		return scanErr
	}
	if exists == 0 {
		return ErrNotFound
	}

	if _, _, secErr := verifySecretProviderTx(ctx, tx, rec.SecretID, rec.Provider); secErr != nil {
		return secErr
	}

	if _, execErr := tx.ExecContext(
		ctx,
		`UPDATE ddns_entries
		 SET iam = ?, provider = ?, secret_id = ?, domain = ?, ip_version = ?, zone_id = ?, ttl = ?, enabled = ?, updated_at = ?
		 WHERE id = ?`,
		rec.IAM,
		rec.Provider,
		rec.SecretID,
		rec.Domain,
		rec.IPVersion,
		rec.ZoneID,
		rec.TTL,
		boolToInt(rec.Enabled),
		time.Now().Unix(),
		rec.ID,
	); execErr != nil {
		return execErr
	}

	return tx.Commit()
}

func verifySecretProviderTx(
	ctx context.Context,
	tx *sql.Tx,
	secretID int64,
	wantProvider string,
) (secretName string, creds map[string]string, err error) {
	var provider, credJSON string
	err = tx.QueryRowContext(
		ctx,
		`SELECT name, provider, credentials_json FROM ddns_secrets WHERE id = ?`,
		secretID,
	).Scan(&secretName, &provider, &credJSON)
	if err != nil {
		return "", nil, notFoundIfNoRows(err)
	}
	if provider != wantProvider {
		return "", nil, ErrProviderMismatch
	}
	creds, err = unmarshalStringMap(credJSON)
	if err != nil {
		return "", nil, err
	}
	return secretName, creds, nil
}

// DeleteDDNSRecord deletes a ddns_entries row by id.
func (db *DB) DeleteDDNSRecord(ctx context.Context, id int64) error {
	res, err := db.sql.ExecContext(ctx, `DELETE FROM ddns_entries WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return ensureRowsAffected(res)
}

// ListWebhookRecords returns all webhook_entries ordered by id ascending.
func (db *DB) ListWebhookRecords(ctx context.Context) ([]WebhookRecord, error) {
	rows, err := db.sql.QueryContext(
		ctx,
		`SELECT id, iam, url, method, headers_json, enabled, created_at, updated_at FROM webhook_entries ORDER BY id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []WebhookRecord{}
	for rows.Next() {
		rec, scanErr := scanWebhookRecord(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// GetWebhookRecord fetches a single webhook_entries row by id.
func (db *DB) GetWebhookRecord(ctx context.Context, id int64) (WebhookRecord, error) {
	row := db.sql.QueryRowContext(
		ctx,
		`SELECT id, iam, url, method, headers_json, enabled, created_at, updated_at FROM webhook_entries WHERE id = ?`,
		id,
	)
	rec, err := scanWebhookRecord(row)
	if err != nil {
		return WebhookRecord{}, notFoundIfNoRows(err)
	}
	return rec, nil
}

// CreateWebhookRecord inserts a new webhook_entries row and returns the stored record with generated ID.
func (db *DB) CreateWebhookRecord(ctx context.Context, rec WebhookRecord) (WebhookRecord, error) {
	if rec.Method == "" {
		rec.Method = defaultWebhookMethod
	}
	cleanHeaders := stripMaskedHeaders(rec.Headers)
	headersJSON, err := json.Marshal(cleanHeaders)
	if err != nil {
		return WebhookRecord{}, fmt.Errorf("storage: marshal headers: %w", err)
	}

	now := time.Now().Unix()
	rec.Headers = cleanHeaders
	rec.CreatedAt = now
	rec.UpdatedAt = now

	res, err := db.sql.ExecContext(
		ctx,
		`INSERT INTO webhook_entries (iam, url, method, headers_json, enabled, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		rec.IAM,
		rec.URL,
		rec.Method,
		string(headersJSON),
		boolToInt(rec.Enabled),
		rec.CreatedAt,
		rec.UpdatedAt,
	)
	if err != nil {
		return WebhookRecord{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return WebhookRecord{}, err
	}
	rec.ID = id
	return rec, nil
}

// UpdateWebhookRecord updates a webhook_entries row, retaining existing header values for keys set to SecretMask.
func (db *DB) UpdateWebhookRecord(ctx context.Context, rec WebhookRecord) error {
	if rec.Method == "" {
		rec.Method = defaultWebhookMethod
	}

	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var existingJSON string
	err = tx.QueryRowContext(ctx, `SELECT headers_json FROM webhook_entries WHERE id = ?`, rec.ID).Scan(&existingJSON)
	if err != nil {
		return notFoundIfNoRows(err)
	}

	merged, err := mergeWebhookHeaders(existingJSON, rec.Headers)
	if err != nil {
		return err
	}
	headersBytes, err := json.Marshal(merged)
	if err != nil {
		return fmt.Errorf("storage: marshal headers: %w", err)
	}

	if _, execErr := tx.ExecContext(
		ctx,
		`UPDATE webhook_entries SET iam = ?, url = ?, method = ?, headers_json = ?, enabled = ?, updated_at = ? WHERE id = ?`,
		rec.IAM,
		rec.URL,
		rec.Method,
		string(headersBytes),
		boolToInt(rec.Enabled),
		time.Now().Unix(),
		rec.ID,
	); execErr != nil {
		return execErr
	}

	return tx.Commit()
}

// DeleteWebhookRecord deletes a webhook_entries row by id.
func (db *DB) DeleteWebhookRecord(ctx context.Context, id int64) error {
	res, err := db.sql.ExecContext(ctx, `DELETE FROM webhook_entries WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return ensureRowsAffected(res)
}

// ListTouchRecords returns all touch_entries ordered by id ascending.
func (db *DB) ListTouchRecords(ctx context.Context) ([]TouchRecordRow, error) {
	rows, err := db.sql.QueryContext(
		ctx,
		`SELECT id, iam, path, enabled, created_at, updated_at FROM touch_entries ORDER BY id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []TouchRecordRow{}
	for rows.Next() {
		rec, scanErr := scanTouchRecord(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// GetTouchRecord fetches a single touch_entries row by id.
func (db *DB) GetTouchRecord(ctx context.Context, id int64) (TouchRecordRow, error) {
	row := db.sql.QueryRowContext(
		ctx,
		`SELECT id, iam, path, enabled, created_at, updated_at FROM touch_entries WHERE id = ?`,
		id,
	)
	rec, err := scanTouchRecord(row)
	if err != nil {
		return TouchRecordRow{}, notFoundIfNoRows(err)
	}
	return rec, nil
}

// CreateTouchRecord inserts a new touch_entries row and returns the stored record with generated ID.
func (db *DB) CreateTouchRecord(ctx context.Context, rec TouchRecordRow) (TouchRecordRow, error) {
	now := time.Now().Unix()
	rec.CreatedAt = now
	rec.UpdatedAt = now

	res, err := db.sql.ExecContext(
		ctx,
		`INSERT INTO touch_entries (iam, path, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		rec.IAM,
		rec.Path,
		boolToInt(rec.Enabled),
		rec.CreatedAt,
		rec.UpdatedAt,
	)
	if err != nil {
		return TouchRecordRow{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return TouchRecordRow{}, err
	}
	rec.ID = id
	return rec, nil
}

// UpdateTouchRecord updates a touch_entries row by id.
func (db *DB) UpdateTouchRecord(ctx context.Context, rec TouchRecordRow) error {
	res, err := db.sql.ExecContext(
		ctx,
		`UPDATE touch_entries SET iam = ?, path = ?, enabled = ?, updated_at = ? WHERE id = ?`,
		rec.IAM,
		rec.Path,
		boolToInt(rec.Enabled),
		time.Now().Unix(),
		rec.ID,
	)
	if err != nil {
		return err
	}
	return ensureRowsAffected(res)
}

// DeleteTouchRecord deletes a touch_entries row by id.
func (db *DB) DeleteTouchRecord(ctx context.Context, id int64) error {
	res, err := db.sql.ExecContext(ctx, `DELETE FROM touch_entries WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return ensureRowsAffected(res)
}

// GetSettings loads retention settings, falling back to defaults for any unset keys.
func (db *DB) GetSettings(ctx context.Context) (Settings, error) {
	s := DefaultSettings()

	rows, err := db.sql.QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return s, err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var k, v string
		if scanErr := rows.Scan(&k, &v); scanErr != nil {
			return s, scanErr
		}
		parsed, parseErr := strconv.Atoi(v)
		if parseErr != nil {
			continue
		}
		switch k {
		case "access_log_retention_days":
			s.AccessLogRetentionDays = parsed
		case "audit_log_retention_days":
			s.AuditLogRetentionDays = parsed
		case "ip_history_retention_days":
			s.IPHistoryRetentionDays = parsed
		}
	}
	return s, rows.Err()
}

// UpdateSettings persists retention settings inside a transaction.
func (db *DB) UpdateSettings(ctx context.Context, s Settings) error {
	if s.AccessLogRetentionDays < 0 || s.AuditLogRetentionDays < 0 || s.IPHistoryRetentionDays < 0 {
		return errors.New("storage: retention days must be >= 0")
	}

	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	pairs := [][2]string{
		{"access_log_retention_days", strconv.Itoa(s.AccessLogRetentionDays)},
		{"audit_log_retention_days", strconv.Itoa(s.AuditLogRetentionDays)},
		{"ip_history_retention_days", strconv.Itoa(s.IPHistoryRetentionDays)},
	}
	for _, p := range pairs {
		if _, execErr := tx.ExecContext(
			ctx,
			`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
			p[0],
			p[1],
		); execErr != nil {
			return execErr
		}
	}
	return tx.Commit()
}

// SeedIfEmpty imports payload once when meta['config_seeded'] is unset and all config tables are empty.
//
//nolint:gocritic // hugeParam: value semantics match storage API contract.
func (db *DB) SeedIfEmpty(ctx context.Context, payload BackupPayload) (bool, error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()

	var seededVal string
	err = tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'config_seeded'`).Scan(&seededVal)
	if err == nil && seededVal == "1" {
		return false, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}

	var hasRows int
	err = tx.QueryRowContext(
		ctx,
		`SELECT (EXISTS(SELECT 1 FROM who_entries)
		      OR EXISTS(SELECT 1 FROM ddns_secrets)
		      OR EXISTS(SELECT 1 FROM ddns_entries)
		      OR EXISTS(SELECT 1 FROM webhook_entries)
		      OR EXISTS(SELECT 1 FROM touch_entries))`,
	).Scan(&hasRows)
	if err != nil {
		return false, err
	}
	if hasRows != 0 {
		return false, nil
	}

	if applyErr := applyBackupTx(ctx, tx, &payload, false); applyErr != nil {
		return false, applyErr
	}
	if _, execErr := tx.ExecContext(
		ctx,
		`INSERT INTO meta (key, value) VALUES ('config_seeded', '1') ON CONFLICT(key) DO UPDATE SET value = '1'`,
	); execErr != nil {
		return false, execErr
	}

	if commitErr := tx.Commit(); commitErr != nil {
		return false, commitErr
	}
	return true, nil
}

// ExportBackup exports all configuration records in a config.json-compatible structure, masking secrets when !includeSecrets.
func (db *DB) ExportBackup(ctx context.Context, includeSecrets bool) (BackupPayload, error) {
	whoRecs, err := db.ListWhoRecords(ctx)
	if err != nil {
		return BackupPayload{}, err
	}
	secRecs, err := db.ListDDNSSecrets(ctx)
	if err != nil {
		return BackupPayload{}, err
	}
	ddnsRecs, err := db.ListDDNSRecords(ctx)
	if err != nil {
		return BackupPayload{}, err
	}
	whRecs, err := db.ListWebhookRecords(ctx)
	if err != nil {
		return BackupPayload{}, err
	}
	touchRecs, err := db.ListTouchRecords(ctx)
	if err != nil {
		return BackupPayload{}, err
	}

	out := BackupPayload{
		Who:      make([]BackupWhoEntry, 0, len(whoRecs)),
		Secrets:  make([]BackupSecretEntry, 0, len(secRecs)),
		DDNS:     make([]BackupDDNSEntry, 0, len(ddnsRecs)),
		Webhooks: make([]BackupWebhookEntry, 0, len(whRecs)),
		Touch:    make([]BackupTouchEntry, 0, len(touchRecs)),
	}

	for _, r := range whoRecs {
		entry := BackupWhoEntry{IAM: r.IAM}
		if r.IsAlias {
			entry.Alias = r.Alias
		} else {
			entry.IP = r.IP
			entry.LastUpdate = r.LastUpdate
		}
		out.Who = append(out.Who, entry)
	}

	for _, s := range secRecs {
		creds := copyStringMap(s.Credentials)
		if !includeSecrets {
			creds = ddns.MaskCredentials(s.Provider, s.Credentials, SecretMask)
		}
		out.Secrets = append(out.Secrets, BackupSecretEntry{
			Name:        s.Name,
			Provider:    s.Provider,
			Credentials: creds,
		})
	}

	for _, r := range ddnsRecs {
		out.DDNS = append(out.DDNS, BackupDDNSEntry{
			Provider:  r.Provider,
			Secret:    r.SecretName,
			Domain:    r.Domain,
			IPVersion: r.IPVersion,
			IAM:       r.IAM,
			ZoneID:    r.ZoneID,
			TTL:       r.TTL,
			Enabled:   optionalDisabledPtr(r.Enabled),
		})
	}

	for _, r := range whRecs {
		headers := make(map[string]string, len(r.Headers))
		for k, v := range r.Headers {
			if includeSecrets {
				headers[k] = v
			} else {
				headers[k] = SecretMask
			}
		}
		out.Webhooks = append(out.Webhooks, BackupWebhookEntry{
			IAM:     r.IAM,
			URL:     r.URL,
			Method:  r.Method,
			Headers: headers,
			Enabled: optionalDisabledPtr(r.Enabled),
		})
	}

	for _, r := range touchRecs {
		out.Touch = append(out.Touch, BackupTouchEntry{
			IAM:     r.IAM,
			Path:    r.Path,
			Enabled: optionalDisabledPtr(r.Enabled),
		})
	}

	return out, nil
}

// ImportBackup imports configuration entries in either "merge" or "replace" mode.
//
//nolint:gocritic // hugeParam: value semantics match storage API contract.
func (db *DB) ImportBackup(ctx context.Context, payload BackupPayload, mode string) error {
	if mode != "merge" && mode != "replace" {
		return fmt.Errorf("storage: unsupported import mode %q", mode)
	}

	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if mode == "replace" {
		// Delete ddns_entries before ddns_secrets so ON DELETE RESTRICT is respected.
		for _, tbl := range []string{"ddns_entries", "ddns_secrets", "who_entries", "webhook_entries", "touch_entries"} {
			if _, execErr := tx.ExecContext(ctx, "DELETE FROM "+tbl); execErr != nil {
				return execErr
			}
		}
	}

	if applyErr := applyBackupTx(ctx, tx, &payload, mode == "merge"); applyErr != nil {
		return applyErr
	}
	if _, execErr := tx.ExecContext(
		ctx,
		`INSERT INTO meta (key, value) VALUES ('config_seeded', '1') ON CONFLICT(key) DO UPDATE SET value = '1'`,
	); execErr != nil {
		return execErr
	}

	return tx.Commit()
}

func applyBackupTx(ctx context.Context, tx *sql.Tx, payload *BackupPayload, merge bool) error {
	now := time.Now().Unix()

	if err := importWhoTx(ctx, tx, payload.Who, now); err != nil {
		return err
	}
	if err := importSecretsTx(ctx, tx, payload.Secrets, merge, now); err != nil {
		return err
	}
	if err := importDDNSTx(ctx, tx, payload.DDNS, merge, now); err != nil {
		return err
	}
	if err := importWebhooksTx(ctx, tx, payload.Webhooks, merge, now); err != nil {
		return err
	}
	return importTouchTx(ctx, tx, payload.Touch, merge, now)
}

func importWhoTx(ctx context.Context, tx *sql.Tx, entries []BackupWhoEntry, now int64) error {
	for _, e := range entries {
		if e.IAM == "" {
			continue
		}
		isAlias := len(e.Alias) > 0
		aliasSlice := e.Alias
		if !isAlias {
			aliasSlice = []string{}
		}
		aliasBytes, err := json.Marshal(aliasSlice)
		if err != nil {
			return err
		}

		ip := e.IP
		insertLastUpdate := e.LastUpdate
		switch {
		case isAlias:
			ip = ""
			insertLastUpdate = 0
		case ip != "" && insertLastUpdate <= 0:
			insertLastUpdate = now
		case insertLastUpdate < 0:
			insertLastUpdate = 0
		}

		if _, execErr := tx.ExecContext(
			ctx,
			`INSERT INTO who_entries (iam, ip, is_alias, alias_json, token_hash, last_update, created_at, updated_at)
			 VALUES (?, ?, ?, ?, '', ?, ?, ?)
			 ON CONFLICT(iam) DO UPDATE SET
				ip = CASE WHEN excluded.is_alias = 1 THEN '' WHEN excluded.ip != '' THEN excluded.ip ELSE who_entries.ip END,
				is_alias = excluded.is_alias,
				alias_json = excluded.alias_json,
				last_update = CASE
					WHEN excluded.is_alias = 1 THEN 0
					WHEN ? > 0 THEN ?
					WHEN excluded.ip != who_entries.ip AND excluded.ip != '' THEN ?
					ELSE who_entries.last_update
				END,
				updated_at = excluded.updated_at`,
			e.IAM,
			ip,
			boolToInt(isAlias),
			string(aliasBytes),
			insertLastUpdate,
			now,
			now,
			e.LastUpdate,
			e.LastUpdate,
			now,
		); execErr != nil {
			return execErr
		}
	}
	return nil
}

func importSecretsTx(ctx context.Context, tx *sql.Tx, entries []BackupSecretEntry, merge bool, now int64) error {
	for i := range entries {
		if err := importOneSecretTx(ctx, tx, &entries[i], merge, now); err != nil {
			return err
		}
	}
	return nil
}

func importOneSecretTx(ctx context.Context, tx *sql.Tx, e *BackupSecretEntry, merge bool, now int64) error {
	name := strings.TrimSpace(e.Name)
	if name == "" {
		return nil
	}
	provider := strings.ToLower(strings.TrimSpace(e.Provider))
	if provider == "" {
		provider = defaultDDNSProvider
	}

	if merge {
		updated, err := mergeExistingSecretTx(ctx, tx, name, provider, e.Credentials, now)
		if err != nil || updated {
			return err
		}
	}

	credBytes, err := json.Marshal(stripMaskedCredentials(e.Credentials))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(
		ctx,
		`INSERT INTO ddns_secrets (name, provider, credentials_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		name,
		provider,
		string(credBytes),
		now,
		now,
	)
	return mapUniqueConstraintErr(err)
}

func mergeExistingSecretTx(
	ctx context.Context,
	tx *sql.Tx,
	name, provider string,
	incoming map[string]string,
	now int64,
) (bool, error) {
	var existingID int64
	var existingProvider, existingJSON string
	err := tx.QueryRowContext(
		ctx,
		`SELECT id, provider, credentials_json FROM ddns_secrets WHERE name = ? LIMIT 1`,
		name,
	).Scan(&existingID, &existingProvider, &existingJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if existingProvider != provider {
		return false, ErrProviderMismatch
	}

	merged, err := mergeSecretCredentials(existingProvider, existingJSON, incoming)
	if err != nil {
		return false, err
	}
	credBytes, err := json.Marshal(merged)
	if err != nil {
		return false, err
	}
	_, err = tx.ExecContext(
		ctx,
		`UPDATE ddns_secrets SET credentials_json = ?, updated_at = ? WHERE id = ?`,
		string(credBytes),
		now,
		existingID,
	)
	return true, err
}

func importDDNSTx(ctx context.Context, tx *sql.Tx, entries []BackupDDNSEntry, merge bool, now int64) error {
	for i := range entries {
		if err := importOneDDNSTx(ctx, tx, &entries[i], merge, now); err != nil {
			return err
		}
	}
	return nil
}

func importOneDDNSTx(ctx context.Context, tx *sql.Tx, e *BackupDDNSEntry, merge bool, now int64) error {
	if e.IAM == "" || e.Domain == "" {
		return nil
	}
	provider := strings.ToLower(strings.TrimSpace(e.Provider))
	if provider == "" {
		provider = defaultDDNSProvider
	}
	ttl := e.TTL
	if ttl <= 0 {
		ttl = defaultDDNSTTL
	}
	enabled := boolToInt(enabledOrDefault(e.Enabled))

	secretID, err := resolveSecretByNameTx(ctx, tx, strings.TrimSpace(e.Secret), provider)
	if err != nil {
		return err
	}

	if merge {
		updated, mergeErr := mergeExistingDDNSTx(ctx, tx, e, provider, secretID, ttl, enabled, now)
		if mergeErr != nil || updated {
			return mergeErr
		}
	}

	_, err = tx.ExecContext(
		ctx,
		`INSERT INTO ddns_entries (iam, provider, secret_id, domain, ip_version, zone_id, ttl, enabled, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.IAM,
		provider,
		secretID,
		e.Domain,
		e.IPVersion,
		e.ZoneID,
		ttl,
		enabled,
		now,
		now,
	)
	return err
}

func resolveSecretByNameTx(ctx context.Context, tx *sql.Tx, secretName, wantProvider string) (int64, error) {
	if secretName == "" {
		return 0, ErrNotFound
	}
	var id int64
	var provider string
	err := tx.QueryRowContext(
		ctx,
		`SELECT id, provider FROM ddns_secrets WHERE name = ?`,
		secretName,
	).Scan(&id, &provider)
	if err != nil {
		return 0, notFoundIfNoRows(err)
	}
	if provider != wantProvider {
		return 0, ErrProviderMismatch
	}
	return id, nil
}

func mergeExistingDDNSTx(
	ctx context.Context,
	tx *sql.Tx,
	e *BackupDDNSEntry,
	provider string,
	secretID int64,
	ttl, enabled int,
	now int64,
) (bool, error) {
	var existingID int64
	err := tx.QueryRowContext(
		ctx,
		`SELECT id FROM ddns_entries WHERE iam = ? AND provider = ? AND domain = ? AND ip_version = ? LIMIT 1`,
		e.IAM,
		provider,
		e.Domain,
		e.IPVersion,
	).Scan(&existingID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	_, err = tx.ExecContext(
		ctx,
		`UPDATE ddns_entries SET secret_id = ?, zone_id = ?, ttl = ?, enabled = ?, updated_at = ? WHERE id = ?`,
		secretID,
		e.ZoneID,
		ttl,
		enabled,
		now,
		existingID,
	)
	return true, err
}

func importWebhooksTx(ctx context.Context, tx *sql.Tx, entries []BackupWebhookEntry, merge bool, now int64) error {
	for i := range entries {
		if err := importOneWebhookTx(ctx, tx, &entries[i], merge, now); err != nil {
			return err
		}
	}
	return nil
}

func importOneWebhookTx(ctx context.Context, tx *sql.Tx, e *BackupWebhookEntry, merge bool, now int64) error {
	if e.IAM == "" || e.URL == "" {
		return nil
	}
	method := e.Method
	if method == "" {
		method = defaultWebhookMethod
	}
	enabled := boolToInt(enabledOrDefault(e.Enabled))

	if merge {
		updated, err := mergeExistingWebhookTx(ctx, tx, e, method, enabled, now)
		if err != nil || updated {
			return err
		}
	}

	hdrBytes, err := json.Marshal(stripMaskedHeaders(e.Headers))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(
		ctx,
		`INSERT INTO webhook_entries (iam, url, method, headers_json, enabled, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		e.IAM,
		e.URL,
		method,
		string(hdrBytes),
		enabled,
		now,
		now,
	)
	return err
}

func mergeExistingWebhookTx(
	ctx context.Context,
	tx *sql.Tx,
	e *BackupWebhookEntry,
	method string,
	enabled int,
	now int64,
) (bool, error) {
	var existingID int64
	var existingJSON string
	err := tx.QueryRowContext(
		ctx,
		`SELECT id, headers_json FROM webhook_entries WHERE iam = ? AND url = ? AND method = ? LIMIT 1`,
		e.IAM,
		e.URL,
		method,
	).Scan(&existingID, &existingJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	merged, err := mergeWebhookHeaders(existingJSON, e.Headers)
	if err != nil {
		return false, err
	}
	hdrBytes, err := json.Marshal(merged)
	if err != nil {
		return false, err
	}
	_, err = tx.ExecContext(
		ctx,
		`UPDATE webhook_entries SET headers_json = ?, enabled = ?, updated_at = ? WHERE id = ?`,
		string(hdrBytes),
		enabled,
		now,
		existingID,
	)
	return true, err
}

func importTouchTx(ctx context.Context, tx *sql.Tx, entries []BackupTouchEntry, merge bool, now int64) error {
	for i := range entries {
		if err := importOneTouchTx(ctx, tx, &entries[i], merge, now); err != nil {
			return err
		}
	}
	return nil
}

func importOneTouchTx(ctx context.Context, tx *sql.Tx, e *BackupTouchEntry, merge bool, now int64) error {
	if e.IAM == "" || e.Path == "" {
		return nil
	}
	enabled := boolToInt(enabledOrDefault(e.Enabled))

	if merge {
		updated, err := mergeExistingTouchTx(ctx, tx, e, enabled, now)
		if err != nil || updated {
			return err
		}
	}

	_, err := tx.ExecContext(
		ctx,
		`INSERT INTO touch_entries (iam, path, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		e.IAM,
		e.Path,
		enabled,
		now,
		now,
	)
	return err
}

func mergeExistingTouchTx(ctx context.Context, tx *sql.Tx, e *BackupTouchEntry, enabled int, now int64) (bool, error) {
	var existingID int64
	err := tx.QueryRowContext(
		ctx,
		`SELECT id FROM touch_entries WHERE iam = ? AND path = ? LIMIT 1`,
		e.IAM,
		e.Path,
	).Scan(&existingID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	_, err = tx.ExecContext(
		ctx,
		`UPDATE touch_entries SET enabled = ?, updated_at = ? WHERE id = ?`,
		enabled,
		now,
		existingID,
	)
	return true, err
}

func stripMaskedCredentials(creds map[string]string) map[string]string {
	clean := make(map[string]string, len(creds))
	for k, v := range creds {
		if v == SecretMask {
			clean[k] = ""
		} else {
			clean[k] = v
		}
	}
	return clean
}

func mergeSecretCredentials(provider, existingJSON string, incoming map[string]string) (map[string]string, error) {
	existing, err := unmarshalStringMap(existingJSON)
	if err != nil {
		return nil, err
	}
	nonSecret := make(map[string]bool)
	if spec, ok := ddns.LookupProviderSpec(provider); ok {
		for _, f := range spec.CredentialFields {
			if !f.Secret {
				nonSecret[f.Key] = true
			}
		}
	}

	merged := copyStringMap(existing)
	for k, v := range incoming {
		if v == SecretMask || (!nonSecret[k] && v == "") {
			if prev, ok := existing[k]; ok {
				merged[k] = prev
			}
			continue
		}
		merged[k] = v
	}
	return merged, nil
}

func unmarshalStringMap(raw string) (map[string]string, error) {
	out := map[string]string{}
	if raw == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("storage: unmarshal json map: %w", err)
	}
	if out == nil {
		out = map[string]string{}
	}
	return out, nil
}

func copyStringMap(src map[string]string) map[string]string {
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func mapUniqueConstraintErr(err error) error {
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "unique constraint failed") {
		return fmt.Errorf("%w: %w", ErrConflict, err)
	}
	return err
}

func stripMaskedHeaders(headers map[string]string) map[string]string {
	clean := make(map[string]string, len(headers))
	for k, v := range headers {
		if v != SecretMask {
			clean[k] = v
		}
	}
	return clean
}

func mergeWebhookHeaders(existingJSON string, incoming map[string]string) (map[string]string, error) {
	var existing map[string]string
	if existingJSON != "" {
		if err := json.Unmarshal([]byte(existingJSON), &existing); err != nil {
			return nil, fmt.Errorf("storage: unmarshal existing headers: %w", err)
		}
	}
	merged := make(map[string]string, len(incoming))
	for k, v := range incoming {
		if v == SecretMask {
			if prev, ok := existing[k]; ok {
				merged[k] = prev
			}
			continue
		}
		merged[k] = v
	}
	return merged, nil
}

func optionalDisabledPtr(enabled bool) *bool {
	if enabled {
		return nil
	}
	v := false
	return &v
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanWhoRecord(s rowScanner) (WhoRecord, error) {
	var rec WhoRecord
	var isAliasInt int
	var aliasJSON string
	if err := s.Scan(
		&rec.IAM,
		&rec.IP,
		&isAliasInt,
		&aliasJSON,
		&rec.TokenHash,
		&rec.LastUpdate,
		&rec.CreatedAt,
		&rec.UpdatedAt,
	); err != nil {
		return WhoRecord{}, err
	}
	rec.IsAlias = isAliasInt != 0
	rec.Alias = []string{}
	if aliasJSON != "" {
		if err := json.Unmarshal([]byte(aliasJSON), &rec.Alias); err != nil {
			return WhoRecord{}, fmt.Errorf("storage: unmarshal alias_json: %w", err)
		}
		if rec.Alias == nil {
			rec.Alias = []string{}
		}
	}
	return rec, nil
}

func scanDDNSSecret(s rowScanner) (DDNSSecret, error) {
	var sec DDNSSecret
	var credJSON string
	if err := s.Scan(
		&sec.ID,
		&sec.Name,
		&sec.Provider,
		&credJSON,
		&sec.UsageCount,
		&sec.CreatedAt,
		&sec.UpdatedAt,
	); err != nil {
		return DDNSSecret{}, err
	}
	creds, err := unmarshalStringMap(credJSON)
	if err != nil {
		return DDNSSecret{}, err
	}
	sec.Credentials = creds
	return sec, nil
}

func scanDDNSRecord(s rowScanner) (DDNSRecord, error) {
	var rec DDNSRecord
	var credJSON string
	var enabledInt int
	if err := s.Scan(
		&rec.ID,
		&rec.IAM,
		&rec.Provider,
		&rec.SecretID,
		&rec.SecretName,
		&credJSON,
		&rec.Domain,
		&rec.IPVersion,
		&rec.ZoneID,
		&rec.TTL,
		&enabledInt,
		&rec.CreatedAt,
		&rec.UpdatedAt,
	); err != nil {
		return DDNSRecord{}, err
	}
	creds, err := unmarshalStringMap(credJSON)
	if err != nil {
		return DDNSRecord{}, err
	}
	rec.Credentials = creds
	rec.Enabled = enabledInt != 0
	return rec, nil
}

func scanWebhookRecord(s rowScanner) (WebhookRecord, error) {
	var rec WebhookRecord
	var headersJSON string
	var enabledInt int
	if err := s.Scan(
		&rec.ID,
		&rec.IAM,
		&rec.URL,
		&rec.Method,
		&headersJSON,
		&enabledInt,
		&rec.CreatedAt,
		&rec.UpdatedAt,
	); err != nil {
		return WebhookRecord{}, err
	}
	rec.Enabled = enabledInt != 0
	rec.Headers = map[string]string{}
	if headersJSON != "" {
		if err := json.Unmarshal([]byte(headersJSON), &rec.Headers); err != nil {
			return WebhookRecord{}, fmt.Errorf("storage: unmarshal headers_json: %w", err)
		}
		if rec.Headers == nil {
			rec.Headers = map[string]string{}
		}
	}
	return rec, nil
}

func scanTouchRecord(s rowScanner) (TouchRecordRow, error) {
	var rec TouchRecordRow
	var enabledInt int
	if err := s.Scan(
		&rec.ID,
		&rec.IAM,
		&rec.Path,
		&enabledInt,
		&rec.CreatedAt,
		&rec.UpdatedAt,
	); err != nil {
		return TouchRecordRow{}, err
	}
	rec.Enabled = enabledInt != 0
	return rec, nil
}
