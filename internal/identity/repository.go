package identity

import (
	"context"
	"database/sql"
	"time"
)

type executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type account struct {
	Profile
	hash string
}

type session struct {
	account
	id string
}

func lookupAccount(ctx context.Context, db queryer, username string) (account, error) {
	var a account
	err := db.QueryRowContext(ctx, `
		SELECT admin_id, account_status, password_hash
		FROM admin_accounts WHERE username = $1`, username).Scan(&a.AdminID, &a.Status, &a.hash)
	return a, err
}

const currentSessionSQL = `
	SELECT a.admin_id, a.full_name, a.username, a.email_address, a.phone_number,
		a.preferred_language, a.account_status, a.last_login_at, a.password_hash,
		s.session_id, s.session_expires_at
	FROM admin_sessions s JOIN admin_accounts a USING (admin_id)
	WHERE s.session_token_hash = $1 AND a.account_status = 'active'
		AND s.signed_out_at IS NULL AND s.revoked_at IS NULL
		AND s.session_expires_at > clock_timestamp()`

func currentSession(ctx context.Context, db queryer, digest string) (session, error) {
	var s session
	if digest == "" {
		return s, sql.ErrNoRows
	}
	err := db.QueryRowContext(ctx, currentSessionSQL, digest).Scan(
		&s.AdminID, &s.FullName, &s.Username, &s.EmailAddress, &s.PhoneNumber, &s.Language,
		&s.Status, &s.LastLogin, &s.hash, &s.id, &s.SessionExpiresAt)
	return s, err
}

// Serialize changes against all sessions belonging to one account, then recheck the session.
func lockSession(ctx context.Context, tx *sql.Tx, digest string) (session, error) {
	if digest == "" {
		return session{}, sql.ErrNoRows
	}
	var id string
	err := tx.QueryRowContext(ctx, `
		SELECT a.admin_id FROM admin_accounts a JOIN admin_sessions s USING (admin_id)
		WHERE s.session_token_hash = $1 FOR UPDATE OF a`, digest).Scan(&id)
	if err != nil {
		return session{}, err
	}
	return currentSession(ctx, tx, digest)
}

func issueSession(ctx context.Context, tx *sql.Tx, adminID, digest string, seconds int) (time.Time, error) {
	var expires time.Time
	err := tx.QueryRowContext(ctx, `
		WITH instant AS (SELECT clock_timestamp() AS now)
		INSERT INTO admin_sessions (admin_id, session_token_hash, signed_in_at, session_expires_at)
		SELECT $1, $2, now, now + $3::integer * interval '1 second' FROM instant
		RETURNING session_expires_at`, adminID, digest, seconds).Scan(&expires)
	return expires, err
}

func revokeAll(ctx context.Context, db executor, adminID string) error {
	_, err := db.ExecContext(ctx, `
		UPDATE admin_sessions SET revoked_at = greatest(clock_timestamp(), signed_in_at)
		WHERE admin_id = $1 AND revoked_at IS NULL AND signed_out_at IS NULL`, adminID)
	return err
}

func recordAudit(ctx context.Context, db executor, requestID, action string, actorID, entityID *string, fields ...string) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO audit_events (request_key, action, actor_id, entity_type, entity_id, changes)
		VALUES ($1, $2, $3, 'admin_account', $4,
			CASE WHEN cardinality($5::text[]) > 0 THEN jsonb_build_object('fields', $5::text[])
				ELSE '{}'::jsonb END)`, requestID, action, actorID, entityID, fields)
	return err
}
