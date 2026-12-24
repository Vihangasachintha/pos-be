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

type InvalidField string

func (e InvalidField) Error() string { return "invalid field: " + string(e) }

type HiddenField string

func (e HiddenField) Error() string { return "hidden field: " + string(e) }
