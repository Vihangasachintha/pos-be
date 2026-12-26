package inventory

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/settings"
)

const adjustmentOperation = "stock_adjustment"

var ErrAdjustmentKey = errors.New("stock adjustment key conflict")

type AdjustmentInput struct {
	Kind, Batch, Location, Condition, Quantity, Expected, Reason, Notes, Original, Revision string
}

type AdjustmentPreview struct {
	Revision string             `json:"revision"`
	Current  string             `json:"current_quantity"`
	Changes  []AdjustmentChange `json:"changes"`
}

type AdjustmentChange struct {
	Condition *string `json:"condition,omitempty"`
	Before    string  `json:"before"`
	Change    string  `json:"change"`
	After     string  `json:"after"`
}

type StaleQuantity struct{ Current string }

func (e StaleQuantity) Error() string { return "stock quantity changed" }

func (in AdjustmentInput) normalize(post bool) (AdjustmentInput, error) {
	in.Batch, in.Location, in.Original = strings.ToLower(in.Batch), strings.ToLower(in.Location), strings.ToLower(in.Original)
	in.Reason, in.Notes = strings.TrimSpace(in.Reason), strings.TrimSpace(in.Notes)
	if in.Reason == "" || !validText(in.Reason, 240) {
		return in, database.InvalidField("reason")
	}
	if !validText(in.Notes, 500) || in.Kind == "dispose" && in.Notes == "" {
		return in, database.InvalidField("movement_notes")
	}
	if in.Kind == "offset" {
		if !receiptUUID.MatchString(in.Original) || in.Batch != "" || in.Location != "" || in.Condition != "" || in.Quantity != "" {
			return in, database.InvalidField("original_movement_id")
		}
	} else {
		if !receiptUUID.MatchString(in.Batch) || in.Original != "" {
			return in, database.InvalidField("batch_number")
		}
		if in.Location != "" && !receiptUUID.MatchString(in.Location) {
			return in, database.InvalidField("storage_location")
		}
		if !validCondition(in.Condition) ||
			(in.Kind == "damage" || in.Kind == "hold") && in.Condition != "saleable" {
			return in, database.InvalidField("stock_condition")
		}
		switch in.Kind {
		case "count", "damage", "hold", "dispose":
		default:
			return in, database.InvalidField("movement_type")
		}
		if !receiptDecimal.MatchString(in.Quantity) || in.Kind != "count" && quantityUnits(in.Quantity) == 0 {
			return in, database.InvalidField("on_hand_quantity")
		}
		in.Quantity = canonicalDecimal(in.Quantity)
	}
	if post && (!receiptDecimal.MatchString(in.Expected) || len(in.Revision) != 64) ||
		!post && (in.Expected != "" || in.Revision != "") {
		return in, database.InvalidField("quantity_before")
	}
	in.Expected = canonicalDecimal(in.Expected)
	return in, nil
}

func (s Service) PreviewAdjustment(ctx context.Context, input AdjustmentInput) (AdjustmentPreview, error) {
	var out AdjustmentPreview
	in, err := input.normalize(false)
	if err != nil {
		return out, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	out, _, _, err = planAdjustment(ctx, tx, in, false)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s Service) PostAdjustment(ctx context.Context, actor, trace, key string, input AdjustmentInput) (ReceiptPosted, bool, error) {
	in, err := input.normalize(true)
	if err != nil {
		return ReceiptPosted{}, false, err
	}
	digest, err := database.Revision(in)
	if err != nil {
		return ReceiptPosted{}, false, err
	}
	for attempt := 0; ; attempt++ {
		out, replay, err := s.postAdjustment(ctx, actor, trace, key, digest, in)
		var pg *pgconn.PgError
		if attempt < 2 && ctx.Err() == nil && errors.As(err, &pg) && (pg.Code == "40P01" || pg.Code == "40001") {
			continue
		}
		return out, replay, err
	}
}

func (s Service) postAdjustment(ctx context.Context, actor, trace, key, digest string, in AdjustmentInput) (ReceiptPosted, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ReceiptPosted{}, false, err
	}
	defer tx.Rollback()
	id, replay, err := database.ClaimCommand(ctx, tx, adjustmentOperation, key, actor, digest)
	out := ReceiptPosted{ID: id}
	if errors.Is(err, database.ErrCommandKey) {
		err = ErrAdjustmentKey
	}
	if err != nil {
		return out, false, err
	}
	if replay {
		return out, true, tx.Commit()
	}
	if err := settings.LockConfiguration(ctx, tx, false); err != nil {
		return out, false, err
	}
	_, changes, original, err := planAdjustment(ctx, tx, in, true)
	if err != nil {
		return out, false, err
	}
	kind, ref := "adjustment", "adjustment:"+id
	if in.Kind == "dispose" {
		kind = "loss"
	}
	if original != "" {
		ref += ":offset:" + original
	}
	at := time.Now().UTC().Truncate(time.Microsecond)
	for _, change := range changes {
		if _, err := writeLedgerChange(ctx, tx, change, at, kind, ref, in.Reason, in.Notes, actor); err != nil {
			return out, false, err
		}
	}
	if err := database.Audit(ctx, tx, trace, "stock_adjustment_posted", &actor, adjustmentOperation, &id); err != nil {
		return out, false, err
	}
	if err := finishStockCommand(ctx, tx, adjustmentOperation, key); err != nil {
		return out, false, err
	}
	return out, false, tx.Commit()
}

func planAdjustment(ctx context.Context, tx *sql.Tx, in AdjustmentInput, lock bool) (AdjustmentPreview, []ledgerChange, string, error) {
	var out AdjustmentPreview
	v, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		return out, nil, "", err
	}
	for _, key := range []string{"reason", "stock_condition", "quantity_before", "quantity_change", "quantity_after"} {
		if !v.Enabled(key) {
			return out, nil, "", database.HiddenField(key)
		}
	}
	if !v.Enabled("movement_notes") && (in.Notes != "" || in.Kind == "dispose") {
		return out, nil, "", database.HiddenField("movement_notes")
	}
	var product, unit, cost, source string
	query := `SELECT product_id,unit_purchase_cost::text FROM stock_batches WHERE batch_id = $1`
	if in.Kind == "offset" {
		err = tx.QueryRowContext(ctx, `SELECT product_id, batch_id, reference_number
			FROM stock_movements WHERE movement_id = $1 AND movement_type IN ('adjustment','loss')
			AND reference_number LIKE 'adjustment:%' AND reference_number NOT LIKE '%:offset:%'`, in.Original).
			Scan(&product, &in.Batch, &source)
	} else {
		err = tx.QueryRowContext(ctx, query, in.Batch).Scan(&product, &cost)
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = database.ErrNotFound
	}
	if err != nil {
		return out, nil, "", err
	}
	if lock {
		unit, _, err = lockStockProduct(ctx, tx, product)
	} else {
		err = tx.QueryRowContext(ctx, "SELECT unit_of_measure FROM products WHERE product_id = $1", product).Scan(&unit)
	}
	if err != nil {
		return out, nil, "", err
	}
	var changes []ledgerChange
	var original string
	if source != "" {
		changes, original, err = offsetChanges(ctx, tx, in, source, product, lock, v.Enabled("storage_location"))
	} else {
		changes, err = countedChanges(ctx, tx, in, product, unit, cost, lock, v.Enabled("storage_location"))
	}
	if err != nil {
		return out, nil, "", err
	}
	out.Current = decimalQuantity(changes[0].Before.Quantity)
	out.Revision, err = database.Revision(changes)
	if err != nil {
		return out, nil, "", err
	}
	if lock && (quantityUnits(in.Expected) != changes[0].Before.Quantity || in.Revision != out.Revision) {
		return out, nil, "", StaleQuantity{Current: out.Current}
	}
	for _, change := range changes {
		after := change.Before.Quantity + change.Delta
		switch {
		case after < 0:
			return out, nil, "", ErrInsufficientStock
		case after > maxBucketQuantity || change.Delta == 0:
			return out, nil, "", database.InvalidField("on_hand_quantity")
		}
		condition := change.Condition
		out.Changes = append(out.Changes, AdjustmentChange{&condition, decimalQuantity(change.Before.Quantity),
			signedQuantity(change.Delta), decimalQuantity(after)})
	}
	return out, changes, original, nil
}

func countedChanges(ctx context.Context, tx *sql.Tx, in AdjustmentInput, product, unit, cost string, lock, locationsVisible bool) ([]ledgerChange, error) {
	if err := catalogue.ValidateQuantity(unit, in.Quantity, "on_hand_quantity", in.Kind == "count"); err != nil {
		return nil, err
	}
	if in.Location != "" && !locationsVisible {
		return nil, database.HiddenField("storage_location")
	}
	if in.Location == "" {
		// All historical buckets matter, including a location that is now empty.
		var count int
		err := tx.QueryRowContext(ctx, `SELECT count(DISTINCT storage_location_id), min(storage_location_id::text)
			FROM stock_balances WHERE product_id = $1 AND batch_id = $2`, product, in.Batch).Scan(&count, &in.Location)
		if err != nil {
			return nil, err
		}
		if count != 1 {
			return nil, ErrLocationRequired
		}
	}
	if lock {
		if err := lockActiveLocation(ctx, tx, in.Location); err != nil {
			return nil, err
		}
	}
	key := bucket{product, in.Batch, in.Location, in.Condition}
	from, err := readBucket(ctx, tx, key, lock)
	if err != nil {
		return nil, err
	}
	amount := quantityUnits(in.Quantity)
	delta := -amount
	if in.Kind == "count" {
		delta = amount - from.Quantity
	}
	changes := []ledgerChange{{key, from, delta, cost}}
	if in.Kind == "damage" || in.Kind == "hold" {
		key.Condition = "damaged"
		if in.Kind == "hold" {
			key.Condition = "held"
		}
		to, err := readBucket(ctx, tx, key, lock)
		if err != nil {
			return nil, err
		}
		changes = append(changes, ledgerChange{key, to, amount, cost})
	}
	return changes, nil
}

func offsetChanges(ctx context.Context, tx *sql.Tx, in AdjustmentInput, source, product string, lock, locationsVisible bool) ([]ledgerChange, string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT movement_id, batch_id, storage_location_id, stock_condition,
		quantity_change::text, unit_cost::text FROM stock_movements WHERE reference_number = $1
		AND product_id = $2 AND movement_type IN ('adjustment','loss')
		ORDER BY movement_id`, source, product)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var changes []ledgerChange
	var canonical string
	for rows.Next() {
		change := ledgerChange{bucket: bucket{Product: product}}
		var id, difference string
		if err := rows.Scan(&id, &change.Batch, &change.Location, &change.Condition, &difference, &change.Cost); err != nil {
			return nil, "", err
		}
		change.Delta = -quantityUnits(difference)
		if canonical == "" {
			canonical = id
		}
		if id == in.Original {
			changes = append([]ledgerChange{change}, changes...)
		} else {
			changes = append(changes, change)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	if len(changes) == 0 {
		return nil, "", database.ErrNotFound
	}
	var reversed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM stock_movements
		WHERE product_id = $1 AND movement_type = 'adjustment' AND split_part(reference_number, ':', 3) = 'offset'
		AND split_part(reference_number, ':', 4) = $2)`, product, canonical).Scan(&reversed); err != nil {
		return nil, "", err
	}
	if reversed {
		return nil, "", ErrLedgerConflict
	}
	if !locationsVisible {
		var ambiguous bool
		if err := tx.QueryRowContext(ctx, `SELECT count(DISTINCT storage_location_id) > 1 FROM stock_balances
			WHERE product_id = $1 AND batch_id = $2`, product, in.Batch).Scan(&ambiguous); err != nil {
			return nil, "", err
		}
		if ambiguous {
			return nil, "", ErrLocationRequired
		}
	}
	for i := range changes {
		if lock {
			if err := lockActiveLocation(ctx, tx, changes[i].Location); err != nil {
				return nil, "", err
			}
		}
		state, err := readBucket(ctx, tx, changes[i].bucket, lock)
		if err != nil {
			return nil, "", err
		}
		changes[i].Before = state
	}
	return changes, canonical, nil
}
