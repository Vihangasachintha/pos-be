package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/settings"
)

type Service struct {
	db           *sql.DB
	dummyHash    string
	lifetime     int
	limit        rateLimit
	passwordWork chan struct{}
}

func New(db *sql.DB, lifetime time.Duration) *Service {
	return &Service{
		db: db, lifetime: int(lifetime / time.Second),
		dummyHash:    hashPassword(rand.Text()),
		passwordWork: make(chan struct{}, 4),
	}
}

func newToken() string {
	var data [32]byte
	rand.Read(data[:])
	return base64.RawURLEncoding.EncodeToString(data[:])
}

func tokenDigest(token string) string {
	if len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return ""
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(data) != 32 {
		return ""
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func (s *Service) Deny(ctx context.Context, requestID, reason string) error {
	return recordAudit(ctx, s.db, requestID, reason, nil, nil)
}

func auditedDenial(ctx context.Context, db executor, requestID, action string, actor *string, cause error) error {
	if err := recordAudit(ctx, db, requestID, action, actor, actor); err != nil {
		return err
	}
	return cause
}

func (s *Service) acquirePasswordSlot(key string, allowed int) bool {
	if !s.limit.allow(key, allowed) {
		return false
	}
	select {
	case s.passwordWork <- struct{}{}:
		return true
	default:
		return false
	}
}

func (s *Service) SignIn(ctx context.Context, input SignIn, previousToken, requestID string) (Profile, string, error) {
	var empty Profile
	username := normalizeUsername(input.Username)
	if !usernamePattern.MatchString(username) {
		username = ""
	}
	if !s.acquirePasswordSlot("login:"+username, 10) {
		return empty, "", auditedDenial(ctx, s.db, requestID, "sign_in_throttled", nil, ErrRate)
	}
	defer func() { <-s.passwordWork }()

	a, err := lookupAccount(ctx, s.db, username)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return empty, "", err
	}
	hash := s.dummyHash
	if err == nil {
		hash = a.hash
	}
	password := input.Password
	if !validPassword(password) {
		password = ""
	}
	valid := verifyPassword(password, hash)
	if !valid || a.Status != "active" {
		return empty, "", auditedDenial(ctx, s.db, requestID, "sign_in_denied", nil, ErrCredentials)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, "", err
	}
	defer tx.Rollback()

	var currentHash, status string
	err = tx.QueryRowContext(ctx, `
		SELECT password_hash, account_status FROM admin_accounts WHERE admin_id = $1 FOR UPDATE`,
		a.AdminID).Scan(&currentHash, &status)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (currentHash != hash || status != "active")) {
		_ = tx.Rollback()
		return empty, "", auditedDenial(ctx, s.db, requestID, "sign_in_denied", nil, ErrCredentials)
	}
	if err != nil {
		return empty, "", err
	}
	if _, err = tx.ExecContext(ctx, `
		UPDATE admin_accounts SET last_login_at = clock_timestamp() WHERE admin_id = $1`, a.AdminID); err != nil {
		return empty, "", err
	}
	if old := tokenDigest(previousToken); old != "" {
		_, err = tx.ExecContext(ctx, `
			UPDATE admin_sessions SET revoked_at = greatest(clock_timestamp(), signed_in_at)
			WHERE session_token_hash = $1 AND revoked_at IS NULL AND signed_out_at IS NULL`, old)
		if err != nil {
			return empty, "", err
		}
	}
	token := newToken()
	digest := tokenDigest(token)
	if _, err = issueSession(ctx, tx, a.AdminID, digest, s.lifetime); err != nil {
		return empty, "", err
	}
	saved, err := currentSession(ctx, tx, digest)
	if err != nil {
		return empty, "", err
	}
	if err = recordAudit(ctx, tx, requestID, "sign_in", &a.AdminID, &a.AdminID); err != nil {
		return empty, "", err
	}
	if err = tx.Commit(); err != nil {
		return empty, "", err
	}
	return saved.Profile, token, nil
}

func (s *Service) lookup(ctx context.Context, token, requestID string) (session, error) {
	current, err := currentSession(ctx, s.db, tokenDigest(token))
	if errors.Is(err, sql.ErrNoRows) {
		err = auditedDenial(ctx, s.db, requestID, "session_denied", nil, ErrSession)
	}
	return current, err
}

func (s *Service) Profile(ctx context.Context, token, requestID string) (Profile, error) {
	current, err := s.lookup(ctx, token, requestID)
	return current.Profile, err
}

func (s *Service) SignOut(ctx context.Context, token, requestID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	session, err := lockSession(ctx, tx, tokenDigest(token))
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return auditedDenial(ctx, s.db, requestID, "session_denied", nil, ErrSession)
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE admin_sessions SET signed_out_at = greatest(clock_timestamp(), signed_in_at)
		WHERE session_id = $1`, session.id)
	if err != nil {
		return err
	}
	if err = recordAudit(ctx, tx, requestID, "sign_out", &session.AdminID, &session.AdminID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) Update(ctx context.Context, token, requestID string, patch ProfilePatch) (Profile, string, error) {
	var empty Profile
	before, err := s.lookup(ctx, token, requestID)
	if err != nil {
		return empty, "", err
	}
	if err = patch.normalize(); err != nil {
		return empty, "", err
	}
	var newHash *string
	if patch.sensitive() {
		if patch.CurrentPassword == nil || *patch.CurrentPassword == "" {
			return empty, "", auditedDenial(ctx, s.db, requestID, "reauthentication_denied", &before.AdminID, ErrReauthenticate)
		}
		if !s.acquirePasswordSlot("reauth:"+before.AdminID, 8) {
			return empty, "", auditedDenial(ctx, s.db, requestID, "reauthentication_throttled", &before.AdminID, ErrRate)
		}
		defer func() { <-s.passwordWork }()
		if !verifyPassword(*patch.CurrentPassword, before.hash) {
			return empty, "", auditedDenial(ctx, s.db, requestID, "reauthentication_denied", &before.AdminID, ErrReauthenticate)
		}
		if patch.NewPassword != nil {
			hash := hashPassword(*patch.NewPassword)
			newHash = &hash
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, "", err
	}
	defer tx.Rollback()

	if fields := patch.changedProfileFields(); len(fields) > 0 {
		if err := settings.LockConfiguration(ctx, tx, false); err != nil {
			return empty, "", err
		}
		visibility, err := settings.ReadVisibility(ctx, tx)
		if err != nil {
			return empty, "", err
		}
		for _, field := range fields {
			key := field
			if key == "email_address" || key == "phone_number" {
				key = "admin_" + key
			}
			if !visibility.Enabled(key) {
				return empty, "", database.HiddenField(field)
			}
		}
		if patch.Language != nil {
			languages, err := settings.ReadLanguages(ctx, tx)
			if err != nil {
				return empty, "", err
			}
			if !languages.Enabled(*patch.Language) {
				return empty, "", FieldError("preferred_language")
			}
		}
	}

	digest := tokenDigest(token)
	current, err := lockSession(ctx, tx, digest)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return empty, "", auditedDenial(ctx, s.db, requestID, "session_denied", nil, ErrSession)
	}
	if err != nil {
		return empty, "", err
	}
	if patch.sensitive() && current.hash != before.hash {
		_ = tx.Rollback()
		return empty, "", auditedDenial(ctx, s.db, requestID, "reauthentication_denied", &before.AdminID, ErrReauthenticate)
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE admin_accounts SET
			full_name = coalesce($2, full_name),
			email_address = CASE WHEN $3::text IS NULL THEN email_address ELSE nullif($3, '') END,
			phone_number = CASE WHEN $4::text IS NULL THEN phone_number ELSE nullif($4, '') END,
			preferred_language = coalesce($5, preferred_language),
			password_hash = coalesce($6, password_hash)
		WHERE admin_id = $1`, current.AdminID, patch.FullName, patch.EmailAddress, patch.PhoneNumber, patch.Language, newHash)
	if err != nil {
		return empty, "", err
	}
	var replacement string
	if newHash != nil {
		if err = revokeAll(ctx, tx, current.AdminID); err != nil {
			return empty, "", err
		}
		replacement = newToken()
		digest = tokenDigest(replacement)
		if _, err = issueSession(ctx, tx, current.AdminID, digest, s.lifetime); err != nil {
			return empty, "", err
		}
		if err = recordAudit(ctx, tx, requestID, "password_changed", &current.AdminID, &current.AdminID); err != nil {
			return empty, "", err
		}
	}
	if fields := patch.changedProfileFields(); len(fields) > 0 {
		if err = recordAudit(ctx, tx, requestID, "profile_updated", &current.AdminID, &current.AdminID, fields...); err != nil {
			return empty, "", err
		}
	}
	saved, err := currentSession(ctx, tx, digest)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return empty, "", auditedDenial(ctx, s.db, requestID, "session_denied", nil, ErrSession)
	}
	if err != nil {
		return empty, "", err
	}
	if err = tx.Commit(); err != nil {
		return empty, "", err
	}
	return saved.Profile, replacement, nil
}
