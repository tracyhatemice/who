package storage

import (
	"context"
	"errors"
	"time"
)

// CreateSession stores a new OIDC session keyed by SHA-256 token_hash.
//
//nolint:gocritic // hugeParam: value semantics match storage API contract.
func (db *DB) CreateSession(ctx context.Context, sess Session) error {
	if sess.TokenHash == "" {
		return errors.New("storage: session token_hash must not be empty")
	}
	now := time.Now().Unix()
	if sess.CreatedAt <= 0 {
		sess.CreatedAt = now
	}
	if sess.LastSeenAt <= 0 {
		sess.LastSeenAt = sess.CreatedAt
	}

	_, err := db.sql.ExecContext(
		ctx,
		`INSERT INTO sessions (token_hash, sub, email, email_verified, name, ip, user_agent, created_at, last_seen_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.TokenHash,
		sess.Sub,
		sess.Email,
		boolToInt(sess.EmailVerified),
		sess.Name,
		sess.IP,
		sess.UserAgent,
		sess.CreatedAt,
		sess.LastSeenAt,
		sess.ExpiresAt,
	)
	return err
}

// GetValidSession returns an unexpired session matching tokenHash, or ErrNotFound if missing/expired.
func (db *DB) GetValidSession(ctx context.Context, tokenHash string) (Session, error) {
	row := db.sql.QueryRowContext(
		ctx,
		`SELECT token_hash, sub, email, email_verified, name, ip, user_agent, created_at, last_seen_at, expires_at
		 FROM sessions
		 WHERE token_hash = ? AND expires_at > ?`,
		tokenHash,
		time.Now().Unix(),
	)
	sess, err := scanSession(row)
	if err != nil {
		return Session{}, notFoundIfNoRows(err)
	}
	return sess, nil
}

// TouchSession updates last_seen_at to the current Unix timestamp for tokenHash.
func (db *DB) TouchSession(ctx context.Context, tokenHash string) error {
	res, err := db.sql.ExecContext(
		ctx,
		`UPDATE sessions SET last_seen_at = ? WHERE token_hash = ?`,
		time.Now().Unix(),
		tokenHash,
	)
	if err != nil {
		return err
	}
	return ensureRowsAffected(res)
}

// DeleteSession deletes a session by exact tokenHash (idempotent if already removed).
func (db *DB) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := db.sql.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

// DeleteSessionByPrefix deletes sessions whose token_hash starts with prefix, rejecting empty prefixes.
func (db *DB) DeleteSessionByPrefix(ctx context.Context, prefix string) error {
	if prefix == "" {
		return errors.New("storage: session prefix must not be empty")
	}
	res, err := db.sql.ExecContext(
		ctx,
		`DELETE FROM sessions WHERE token_hash LIKE ? ESCAPE '\'`,
		escapeLike(prefix)+"%",
	)
	if err != nil {
		return err
	}
	return ensureRowsAffected(res)
}

// ListSessions returns all active (unexpired) sessions ordered by last_seen_at descending.
func (db *DB) ListSessions(ctx context.Context) ([]Session, error) {
	rows, err := db.sql.QueryContext(
		ctx,
		`SELECT token_hash, sub, email, email_verified, name, ip, user_agent, created_at, last_seen_at, expires_at
		 FROM sessions
		 WHERE expires_at > ?
		 ORDER BY last_seen_at DESC, created_at DESC`,
		time.Now().Unix(),
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []Session{}
	for rows.Next() {
		sess, scanErr := scanSession(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

// PruneExpiredSessions deletes all sessions with expires_at <= now and returns the deleted row count.
func (db *DB) PruneExpiredSessions(ctx context.Context) (int64, error) {
	res, err := db.sql.ExecContext(
		ctx,
		`DELETE FROM sessions WHERE expires_at <= ?`,
		time.Now().Unix(),
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func scanSession(s rowScanner) (Session, error) {
	var (
		sess          Session
		emailVerified int
	)
	if err := s.Scan(
		&sess.TokenHash,
		&sess.Sub,
		&sess.Email,
		&emailVerified,
		&sess.Name,
		&sess.IP,
		&sess.UserAgent,
		&sess.CreatedAt,
		&sess.LastSeenAt,
		&sess.ExpiresAt,
	); err != nil {
		return Session{}, err
	}
	sess.EmailVerified = emailVerified != 0
	return sess, nil
}
