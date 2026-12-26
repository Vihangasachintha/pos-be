package sales

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"

	"herathsuperpos/backend/internal/database"
)

func command[T any](ctx context.Context, db *sql.DB, operation, actor, key string, input any,
	post func(*sql.Tx, string) (T, string, error)) (T, bool, error) {
	digest, err := database.Revision(input)
	var out T
	if err != nil {
		return out, false, err
	}
	for attempt := 0; ; attempt++ {
		out, replay, err := runCommand(ctx, db, operation, actor, key, digest, post)
		var pg *pgconn.PgError
		if attempt < 2 && ctx.Err() == nil && errors.As(err, &pg) && (pg.Code == "40001" || pg.Code == "40P01") {
			continue
		}
		return out, replay, err
	}
}

func runCommand[T any](ctx context.Context, db *sql.DB, operation, actor, key, digest string,
	post func(*sql.Tx, string) (T, string, error)) (T, bool, error) {
	var out T
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return out, false, err
	}
	defer tx.Rollback()
	id, replay, err := database.ClaimCommand(ctx, tx, operation, key, actor, digest)
	if err != nil {
		return out, false, err
	}
	if replay {
		var payload []byte
		if err := tx.QueryRowContext(ctx, `SELECT result_payload FROM command_receipts WHERE operation = $1 AND request_key = $2`,
			operation, key).Scan(&payload); err != nil {
			return out, false, err
		}
		if err := json.Unmarshal(payload, &out); err != nil {
			return out, false, err
		}
		return out, true, tx.Commit()
	}
	out, resultID, err := post(tx, id)
	if err != nil {
		return out, false, err
	}
	payload, err := json.Marshal(out)
	if err != nil {
		return out, false, err
	}
	if err := database.ExpectOne(tx.ExecContext(ctx, `UPDATE command_receipts SET completed_at = clock_timestamp(),
		result_id = $3, result_payload = $4 WHERE operation = $1 AND request_key = $2 AND completed_at IS NULL`,
		operation, key, resultID, payload)); err != nil {
		return out, false, err
	}
	return out, false, tx.Commit()
}
