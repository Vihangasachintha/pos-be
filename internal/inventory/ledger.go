package inventory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"herathsuperpos/backend/internal/database"
)

const maxBucketQuantity int64 = 999999999999999999

var (
	ErrInsufficientStock = errors.New("insufficient eligible stock")
	ErrLocationRequired  = errors.New("stock location requires explicit resolution")
	ErrLedgerConflict    = errors.New("stock movement already recorded or reversed")
	errStockCommandKey   = errors.New("stock command key conflict")
)

type bucket struct {
	Product, Batch, Location, Condition string
}

type bucketState struct {
	Quantity int64
	Updated  *time.Time
}

type ledgerChange struct {
	bucket
	Before bucketState
	Delta  int64
	Cost   string
}

func quantityUnits(value string) int64 {
	whole, fraction, _ := strings.Cut(value, ".")
	result, err := strconv.ParseInt(whole+fraction+strings.Repeat("0", 6-len(fraction)), 10, 64)
	if err != nil {
		panic("invalid validated stock quantity")
	}
	return result
}

func decimalQuantity(value int64) string {
	return fmt.Sprintf("%d.%06d", value/1_000_000, value%1_000_000)
}

func signedQuantity(value int64) string {
	if value < 0 {
		return "-" + decimalQuantity(-value)
	}
	return decimalQuantity(value)
}

func validCondition(value string) bool {
	return value == "saleable" || value == "held" || value == "damaged"
}

func lockStockProduct(ctx context.Context, tx *sql.Tx, id string) (unit, status string, err error) {
	err = tx.QueryRowContext(ctx, `SELECT unit_of_measure, product_status FROM products
		WHERE product_id = $1 FOR UPDATE`, id).Scan(&unit, &status)
	if errors.Is(err, sql.ErrNoRows) {
		err = database.ErrNotFound
	}
	return
}

func readBucket(ctx context.Context, tx *sql.Tx, key bucket, lock bool) (bucketState, error) {
	var state bucketState
	var value string
	query := `SELECT on_hand_quantity::text, updated_at FROM stock_balances
		WHERE product_id = $1 AND batch_id = $2 AND storage_location_id = $3 AND stock_condition = $4`
	if lock {
		query += " FOR UPDATE"
	}
	err := tx.QueryRowContext(ctx, query, key.Product, key.Batch, key.Location, key.Condition).Scan(&value, &state.Updated)
	if errors.Is(err, sql.ErrNoRows) {
		return state, nil
	}
	if err == nil {
		state.Quantity = quantityUnits(value)
	}
	return state, err
}

func writeLedgerChange(ctx context.Context, tx *sql.Tx, change ledgerChange, at time.Time,
	kind, reference, reason, notes, actor string) (string, error) {
	after := change.Before.Quantity + change.Delta
	if after < 0 {
		return "", ErrInsufficientStock
	}
	if after > maxBucketQuantity {
		return "", database.InvalidField("on_hand_quantity")
	}
	if err := database.ExpectOne(tx.ExecContext(ctx, `INSERT INTO stock_balances
		(product_id,batch_id,storage_location_id,stock_condition,on_hand_quantity,updated_at)
		VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (product_id,batch_id,storage_location_id,stock_condition)
		DO UPDATE SET on_hand_quantity = excluded.on_hand_quantity, updated_at = excluded.updated_at`,
		change.Product, change.Batch, change.Location, change.Condition, decimalQuantity(after), at)); err != nil {
		return "", err
	}
	var id string
	err := tx.QueryRowContext(ctx, `INSERT INTO stock_movements
		(movement_date_and_time,movement_type,product_id,batch_id,storage_location_id,stock_condition,
		quantity_before,quantity_change,quantity_after,unit_cost,reference_number,reason,notes,admin_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,nullif($12,''),nullif($13,''),$14)
		RETURNING movement_id`, at, kind, change.Product, change.Batch, change.Location, change.Condition,
		decimalQuantity(change.Before.Quantity), signedQuantity(change.Delta), decimalQuantity(after),
		change.Cost, reference, reason, notes, actor).Scan(&id)
	return id, err
}

func lockActiveLocation(ctx context.Context, tx *sql.Tx, id string) error {
	var active bool
	err := tx.QueryRowContext(ctx, `SELECT location_status = 'active' FROM stock_locations
		WHERE storage_location_id = $1 FOR SHARE`, id).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !active {
		return database.InvalidField("storage_location")
	}
	return err
}

// Claim and finish use the caller's transaction, so a failed writer leaves no completed replay.
func claimStockCommand(ctx context.Context, tx *sql.Tx, operation, key, actor, digest string) (id string, replay bool, err error) {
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
		return id, false, err
	}
	if savedActor != actor || savedDigest != digest {
		return id, false, errStockCommandKey
	}
	if !complete {
		return id, false, errors.New("incomplete stock command")
	}
	return id, true, nil
}

func finishStockCommand(ctx context.Context, tx *sql.Tx, operation, key string) error {
	return database.ExpectOne(tx.ExecContext(ctx, `UPDATE command_receipts SET completed_at = clock_timestamp()
		WHERE operation = $1 AND request_key = $2 AND completed_at IS NULL`, operation, key))
}
