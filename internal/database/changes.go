package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
)

// Revision identifies a snapshot of JSON-serializable values.
func Revision(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

type Executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func Audit(ctx context.Context, db Executor, requestID, action string, actorID *string, entity string, entityID *string, fields ...string) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO audit_events (request_key, action, actor_id, entity_type, entity_id, changes)
		VALUES ($1, $2, $3, $4, $5,
			CASE WHEN cardinality($6::text[]) > 0 THEN jsonb_build_object('fields', $6::text[])
			ELSE '{}'::jsonb END)`, requestID, action, actorID, entity, entityID, fields)
	return err
}

func ExpectOne(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return errors.New("expected exactly one changed row")
	}
	return err
}

var ErrStale = errors.New("stale revision")
var ErrNotFound = errors.New("record not found")
var ErrCommandKey = errors.New("command key conflict")

// ClaimCommand serializes duplicate keys inside the caller's transaction.
// A rollback releases the claim along with the operation's other effects.
func ClaimCommand(ctx context.Context, tx *sql.Tx, operation, key, actor, digest string) (id string, replay bool, err error) {
	err = tx.QueryRowContext(ctx, `INSERT INTO command_receipts (operation, request_key, actor_id, request_digest)
		VALUES ($1,$2,$3,$4) ON CONFLICT (operation, request_key) DO NOTHING RETURNING result_id`,
		operation, key, actor, digest).Scan(&id)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, false, err
	}
	var savedActor, savedDigest string
	var complete bool
	err = tx.QueryRowContext(ctx, `SELECT actor_id,request_digest,result_id,completed_at IS NOT NULL
		FROM command_receipts WHERE operation = $1 AND request_key = $2`, operation, key).
		Scan(&savedActor, &savedDigest, &id, &complete)
	if err != nil {
		return "", false, err
	}
	if savedActor != actor || savedDigest != digest {
		return "", false, ErrCommandKey
	}
	if !complete {
		return "", false, errors.New("incomplete command receipt")
	}
	return id, true, nil
}

type InvalidField string

func (e InvalidField) Error() string { return "invalid field: " + string(e) }

type HiddenField string

func (e HiddenField) Error() string { return "hidden field: " + string(e) }
