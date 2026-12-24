package identity

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// AddAdmin uses an operator connection. Runtime sessions cannot provision accounts.
func AddAdmin(ctx context.Context, db *sql.DB, username, name, password string, bootstrap bool) error {
	if !validNewPassword(password) {
		return FieldError("new_password")
	}
	action := "admin_added"
	if bootstrap {
		action = "admin_bootstrapped"
	}
	return createAdmin(ctx, db, username, name, "", password, bootstrap, action)
}

func createAdmin(ctx context.Context, db *sql.DB, username, name, email, password string, bootstrap bool, action string) error {
	username = normalizeUsername(username)
	if !usernamePattern.MatchString(username) {
		return FieldError("username")
	}
	profile := ProfilePatch{FullName: &name, EmailAddress: &email}
	if err := profile.normalize(); err != nil {
		return err
	}
	hash := hashPassword(password)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "LOCK TABLE admin_accounts IN EXCLUSIVE MODE"); err != nil {
		return err
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM admin_accounts)").Scan(&exists); err != nil {
		return err
	}
	if bootstrap && exists {
		return ErrBootstrapped
	}
	if !bootstrap && !exists {
		return ErrNeedsBootstrap
	}

	var id string
	err = tx.QueryRowContext(ctx, `
		INSERT INTO admin_accounts (username, full_name, email_address, password_hash)
		VALUES ($1, $2, nullif($3, ''), $4)
		RETURNING admin_id`, username, *profile.FullName, *profile.EmailAddress, hash).Scan(&id)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrUsernameUsed
	}
	if err != nil {
		return err
	}

	if err = recordAudit(ctx, tx, RequestID(), action, nil, &id); err != nil {
		return err
	}
	return tx.Commit()
}

// SetAccountStatus serializes operator status changes and revokes sessions when access ends.
func SetAccountStatus(ctx context.Context, db *sql.DB, username, status string) error {
	if status != "active" && status != "locked" && status != "disabled" {
		return FieldError("account_status")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "LOCK TABLE admin_accounts IN EXCLUSIVE MODE"); err != nil {
		return err
	}
	account, err := lookupAccount(ctx, tx, normalizeUsername(username))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUnknownAccount
	}
	if err != nil {
		return err
	}
	if account.Status == status {
		return tx.Commit()
	}

	if status != "active" && account.Status == "active" {
		var otherActive bool
		err = tx.QueryRowContext(ctx, `
			SELECT EXISTS(SELECT 1 FROM admin_accounts WHERE account_status = 'active' AND admin_id <> $1)`,
			account.AdminID).Scan(&otherActive)
		if err != nil {
			return err
		}
		if !otherActive {
			return ErrLastActive
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE admin_accounts SET account_status = $2 WHERE admin_id = $1",
		account.AdminID, status); err != nil {
		return err
	}
	if status != "active" {
		if err = revokeAll(ctx, tx, account.AdminID); err != nil {
			return err
		}
	}
	if err = recordAudit(ctx, tx, RequestID(), "admin_"+status, nil, &account.AdminID); err != nil {
		return err
	}
	return tx.Commit()
}
