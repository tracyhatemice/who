package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"

	// Register the pure-Go "sqlite" driver for database/sql.
	_ "modernc.org/sqlite"
)

const schemaV3SQL = `
CREATE TABLE IF NOT EXISTS meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

INSERT OR IGNORE INTO settings (key, value) VALUES
	('access_log_retention_days', '30'),
	('audit_log_retention_days', '90'),
	('ip_history_retention_days', '0');

CREATE TABLE IF NOT EXISTS who_entries (
	iam TEXT PRIMARY KEY,
	ip TEXT NOT NULL DEFAULT '',
	is_alias INTEGER NOT NULL DEFAULT 0,
	alias_json TEXT NOT NULL DEFAULT '[]',
	token_hash TEXT NOT NULL DEFAULT '',
	last_update INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS ddns_secrets (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL UNIQUE,
	provider TEXT NOT NULL,
	credentials_json TEXT NOT NULL DEFAULT '{}',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS ddns_entries (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	iam TEXT NOT NULL,
	provider TEXT NOT NULL,
	secret_id INTEGER NOT NULL REFERENCES ddns_secrets(id) ON DELETE RESTRICT,
	domain TEXT NOT NULL,
	ip_version TEXT NOT NULL DEFAULT '',
	zone_id TEXT NOT NULL DEFAULT '',
	ttl INTEGER NOT NULL DEFAULT 300,
	enabled INTEGER NOT NULL DEFAULT 1,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_ddns_entries_secret_id ON ddns_entries (secret_id);

CREATE TABLE IF NOT EXISTS webhook_entries (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	iam TEXT NOT NULL,
	url TEXT NOT NULL,
	method TEXT NOT NULL DEFAULT 'POST',
	headers_json TEXT NOT NULL DEFAULT '{}',
	enabled INTEGER NOT NULL DEFAULT 1,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS touch_entries (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	iam TEXT NOT NULL,
	path TEXT NOT NULL,
	enabled INTEGER NOT NULL DEFAULT 1,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS ip_history (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	iam TEXT NOT NULL,
	old_ip TEXT NOT NULL DEFAULT '',
	new_ip TEXT NOT NULL,
	source TEXT NOT NULL,
	client_ip TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_ip_history_iam_created_at ON ip_history (iam, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ip_history_created_at ON ip_history (created_at DESC);

CREATE TABLE IF NOT EXISTS delivery_logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	history_id INTEGER REFERENCES ip_history(id) ON DELETE CASCADE,
	iam TEXT NOT NULL,
	kind TEXT NOT NULL,
	target_id INTEGER NOT NULL DEFAULT 0,
	target TEXT NOT NULL,
	status TEXT NOT NULL,
	http_status INTEGER NOT NULL DEFAULT 0,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	error TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_delivery_logs_history_id ON delivery_logs (history_id);
CREATE INDEX IF NOT EXISTS idx_delivery_logs_kind_target_created_at ON delivery_logs (kind, target_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_delivery_logs_created_at ON delivery_logs (created_at DESC);

CREATE TABLE IF NOT EXISTS access_logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	kind TEXT NOT NULL,
	method TEXT NOT NULL,
	path TEXT NOT NULL,
	iam TEXT NOT NULL DEFAULT '',
	client_ip TEXT NOT NULL DEFAULT '',
	result_ip TEXT NOT NULL DEFAULT '',
	status_code INTEGER NOT NULL,
	changed INTEGER NOT NULL DEFAULT 0,
	duration_us INTEGER NOT NULL DEFAULT 0,
	user_agent TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_access_logs_created_at ON access_logs (created_at DESC);
CREATE INDEX IF NOT EXISTS idx_access_logs_kind_created_at ON access_logs (kind, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_access_logs_iam_created_at ON access_logs (iam, created_at DESC);

CREATE TABLE IF NOT EXISTS audit_logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	actor_sub TEXT NOT NULL DEFAULT '',
	actor_email TEXT NOT NULL DEFAULT '',
	category TEXT NOT NULL,
	action TEXT NOT NULL,
	target TEXT NOT NULL DEFAULT '',
	summary TEXT NOT NULL,
	ip TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_audit_logs_created_at ON audit_logs (created_at DESC);
CREATE INDEX IF NOT EXISTS idx_audit_logs_category_created_at ON audit_logs (category, created_at DESC);

CREATE TABLE IF NOT EXISTS sessions (
	token_hash TEXT PRIMARY KEY,
	sub TEXT NOT NULL,
	email TEXT NOT NULL DEFAULT '',
	email_verified INTEGER NOT NULL DEFAULT 0,
	name TEXT NOT NULL DEFAULT '',
	ip TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	last_seen_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_sessions_expires_at ON sessions (expires_at);
`

// DB wraps the pure-Go SQLite database handle and file location.
type DB struct {
	sql  *sql.DB
	path string
}

// Open opens (or creates) <dataDir>/who.db in WAL mode and applies schema migrations.
func Open(dataDir string) (*DB, error) {
	if dataDir == "" {
		return nil, errors.New("storage: dataDir must not be empty")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("storage: create data dir: %w", err)
	}

	absDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("storage: resolve data dir: %w", err)
	}
	dbPath := filepath.Join(absDir, "who.db")

	dsnURL := url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(dbPath),
		RawQuery: "_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)",
	}

	sqlDB, err := sql.Open("sqlite", dsnURL.String())
	if err != nil {
		return nil, fmt.Errorf("storage: open sqlite: %w", err)
	}

	// Single pooled connection prevents SQLITE_BUSY write-upgrade contention across goroutines.
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)

	db := &DB{
		sql:  sqlDB,
		path: dbPath,
	}
	if migErr := db.migrate(context.Background()); migErr != nil {
		_ = sqlDB.Close()
		return nil, migErr
	}
	return db, nil
}

// Close closes the underlying SQLite connection pool.
func (db *DB) Close() error {
	if db == nil || db.sql == nil {
		return nil
	}
	return db.sql.Close()
}

// DBSize returns the total on-disk byte size of who.db (including WAL/SHM files if present).
func (db *DB) DBSize() (int64, error) {
	info, err := os.Stat(db.path)
	if err != nil {
		return 0, fmt.Errorf("storage: stat db: %w", err)
	}
	total := info.Size()

	for _, suffix := range []string{"-wal", "-shm"} {
		aux, statErr := os.Stat(db.path + suffix)
		if statErr == nil {
			total += aux.Size()
		} else if !errors.Is(statErr, fs.ErrNotExist) {
			return 0, fmt.Errorf("storage: stat %s: %w", suffix, statErr)
		}
	}
	return total, nil
}

func (db *DB) migrate(ctx context.Context) error {
	if _, err := db.sql.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		return fmt.Errorf("storage: ensure meta table: %w", err)
	}

	var rawVersion string
	err := db.sql.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&rawVersion)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("storage: read schema_version: %w", err)
	}

	version := 0
	if rawVersion != "" {
		parsed, parseErr := strconv.Atoi(rawVersion)
		if parseErr != nil {
			return fmt.Errorf("storage: invalid schema_version %q: %w", rawVersion, parseErr)
		}
		version = parsed
	}

	if version >= 3 {
		return nil
	}

	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: begin migration tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := applyMigrationSteps(ctx, tx, version); err != nil {
		return err
	}

	if _, execErr := tx.ExecContext(
		ctx,
		`INSERT INTO meta (key, value) VALUES ('schema_version', '3') ON CONFLICT(key) DO UPDATE SET value = '3'`,
	); execErr != nil {
		return fmt.Errorf("storage: set schema_version: %w", execErr)
	}

	if commitErr := tx.Commit(); commitErr != nil {
		return fmt.Errorf("storage: commit migration tx: %w", commitErr)
	}
	return nil
}

func applyMigrationSteps(ctx context.Context, tx *sql.Tx, version int) error {
	if version < 2 {
		if err := applySchemaV3Base(ctx, tx, version); err != nil {
			return err
		}
	}
	if version >= 1 && version < 3 {
		return ensureSessionsEmailVerifiedColumn(ctx, tx)
	}
	return nil
}

func applySchemaV3Base(ctx context.Context, tx *sql.Tx, version int) error {
	if version == 1 {
		if _, dropErr := tx.ExecContext(ctx, `DROP TABLE IF EXISTS ddns_entries`); dropErr != nil {
			return fmt.Errorf("storage: drop v1 ddns_entries: %w", dropErr)
		}
	}
	if _, execErr := tx.ExecContext(ctx, schemaV3SQL); execErr != nil {
		return fmt.Errorf("storage: apply schema v3: %w", execErr)
	}
	if version == 1 {
		if _, delErr := tx.ExecContext(ctx, `DELETE FROM delivery_logs WHERE kind = 'ddns'`); delErr != nil {
			return fmt.Errorf("storage: purge v1 ddns delivery_logs: %w", delErr)
		}
	}
	return nil
}

func ensureSessionsEmailVerifiedColumn(ctx context.Context, tx *sql.Tx) error {
	hasEmailVerified, colErr := tableHasColumn(ctx, tx, "sessions", "email_verified")
	if colErr != nil {
		return fmt.Errorf("storage: inspect sessions columns: %w", colErr)
	}
	if hasEmailVerified {
		return nil
	}
	if _, alterErr := tx.ExecContext(ctx, `ALTER TABLE sessions ADD COLUMN email_verified INTEGER NOT NULL DEFAULT 0`); alterErr != nil {
		return fmt.Errorf("storage: add sessions.email_verified: %w", alterErr)
	}
	return nil
}

func tableHasColumn(ctx context.Context, tx *sql.Tx, table, column string) (bool, error) {
	rows, err := tx.QueryContext(ctx, fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			cid     int
			name    string
			colType string
			notNull int
			dfltVal sql.NullString
			pk      int
		)
		if scanErr := rows.Scan(&cid, &name, &colType, &notNull, &dfltVal, &pk); scanErr != nil {
			return false, scanErr
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func enabledOrDefault(v *bool) bool {
	if v == nil {
		return true
	}
	return *v
}

func notFoundIfNoRows(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return err
}

func ensureRowsAffected(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
