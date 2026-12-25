package inventory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/jackc/pgx/v5/pgconn"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/settings"
)

const receiptOperation = "stock_receipt"
const maxReceiptRows = 50

var (
	ErrReceiptKey        = errors.New("stock receipt key conflict")
	ErrSupplierInvoice   = errors.New("supplier invoice already received")
	ErrOpeningAfterStock = errors.New("product already has stock history")
	ErrExpiredReceiptLot = errors.New("receipt lot is expired")
	receiptUUID          = regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$`)
	receiptDecimal       = regexp.MustCompile(`^(0|[1-9][0-9]{0,11})(\.[0-9]{1,6})?$`)
	receiptInstant       = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,6})?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)
	colombo              = func() *time.Location {
		location, err := time.LoadLocation("Asia/Colombo")
		if err != nil {
			panic(err)
		}
		return location
	}()
)

type ReceiptInput struct {
	Kind, SupplierID, Invoice, BillingDate, Arrival, Verification string
	Rows                                                          []ReceiptRowInput
}

type ReceiptRowInput struct {
	ProductID, Number, Expiry, Quantity, Cost, LocationID, Condition string
}

type ReceiptPosted struct {
	ID string `json:"id"`
}

type ReceiptRowError struct {
	Index int
	Cause error
}

func (e ReceiptRowError) Error() string { return e.Cause.Error() }
func (e ReceiptRowError) Unwrap() error { return e.Cause }

// Normalize only submitted values. Current policy and stock must not change a retry's digest.
func (in ReceiptInput) normalized() (ReceiptInput, error) {
	in.SupplierID = strings.ToLower(in.SupplierID)
	in.Invoice = strings.TrimSpace(in.Invoice)
	in.Verification = strings.TrimSpace(in.Verification)
	switch in.Kind {
	case "purchase":
		if !receiptUUID.MatchString(in.SupplierID) {
			return in, database.InvalidField("supplier")
		}
		if in.Verification != "" {
			return in, database.InvalidField("verification_reference")
		}
	case "opening":
		if in.SupplierID != "" || in.Invoice != "" || in.BillingDate != "" {
			return in, database.InvalidField("supplier")
		}
		if in.Verification == "" || !validText(in.Verification, 120) {
			return in, database.InvalidField("verification_reference")
		}
	default:
		return in, database.InvalidField("kind")
	}
	if !validText(in.Invoice, 120) {
		return in, database.InvalidField("supplier_invoice_number")
	}
	if !validReceiptDate(in.BillingDate) {
		return in, database.InvalidField("supplier_billing_date")
	}
	if in.Arrival != "" {
		at, err := time.Parse(time.RFC3339Nano, in.Arrival)
		if err != nil || !receiptInstant.MatchString(in.Arrival) || at.Year() < 1 || at.UTC().Year() < 1 || at.UTC().Year() > 9999 {
			return in, database.InvalidField("received_at")
		}
		in.Arrival = at.UTC().Format(time.RFC3339Nano)
	}
	if len(in.Rows) < 1 || len(in.Rows) > maxReceiptRows {
		return in, database.InvalidField("rows")
	}
	in.Rows = slices.Clone(in.Rows)
	for i := range in.Rows {
		row := &in.Rows[i]
		row.ProductID = strings.ToLower(row.ProductID)
		row.LocationID = strings.ToLower(row.LocationID)
		row.Number = strings.TrimSpace(row.Number)
		if !receiptUUID.MatchString(row.ProductID) {
			return in, ReceiptRowError{i, database.InvalidField("product_name")}
		}
		if row.LocationID != "" && !receiptUUID.MatchString(row.LocationID) {
			return in, ReceiptRowError{i, database.InvalidField("storage_location")}
		}
		if !validText(row.Number, 120) {
			return in, ReceiptRowError{i, database.InvalidField("batch_number")}
		}
		if !validReceiptDate(row.Expiry) {
			return in, ReceiptRowError{i, database.InvalidField("expiry_date")}
		}
		if !receiptDecimal.MatchString(row.Quantity) {
			return in, ReceiptRowError{i, database.InvalidField("received_quantity")}
		}
		if !receiptDecimal.MatchString(row.Cost) {
			return in, ReceiptRowError{i, database.InvalidField("unit_purchase_cost")}
		}
		row.Quantity, row.Cost = canonicalDecimal(row.Quantity), canonicalDecimal(row.Cost)
		if row.Quantity == "0" {
			return in, ReceiptRowError{i, database.InvalidField("received_quantity")}
		}
		if row.Condition == "" {
			row.Condition = "saleable"
		}
		switch row.Condition {
		case "saleable":
		case "held", "damaged":
			if in.Kind != "opening" {
				return in, ReceiptRowError{i, database.InvalidField("stock_condition")}
			}
		default:
			return in, ReceiptRowError{i, database.InvalidField("stock_condition")}
		}
	}
	return in, nil
}

func validReceiptDate(value string) bool {
	if value == "" {
		return true
	}
	date, err := time.Parse(time.DateOnly, value)
	return err == nil && date.Year() > 0 && date.Format(time.DateOnly) == value
}

func canonicalDecimal(value string) string {
	if strings.Contains(value, ".") {
		return strings.TrimSuffix(strings.TrimRight(value, "0"), ".")
	}
	return value
}

func (s Service) PostReceipt(ctx context.Context, actor, trace, key string, input ReceiptInput) (ReceiptPosted, bool, error) {
	input, err := input.normalized()
	if err != nil {
		return ReceiptPosted{}, false, err
	}
	digest, err := database.Revision(input)
	if err != nil {
		return ReceiptPosted{}, false, err
	}
	for attempt := 0; ; attempt++ {
		out, replay, err := s.postReceipt(ctx, actor, trace, key, digest, input)
		var pg *pgconn.PgError
		if attempt < 2 && ctx.Err() == nil && errors.As(err, &pg) && (pg.Code == "40P01" || pg.Code == "40001") {
			continue
		}
		if errors.As(err, &pg) && pg.ConstraintName == "stock_receipt_supplier_invoice_unique" {
			err = ErrSupplierInvoice
		}
		return out, replay, err
	}
}

func (s Service) postReceipt(ctx context.Context, actor, trace, key, digest string, input ReceiptInput) (ReceiptPosted, bool, error) {
	var out ReceiptPosted
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, false, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `INSERT INTO command_receipts (operation, request_key, actor_id, request_digest)
		VALUES ($1, $2, $3, $4) ON CONFLICT (operation, request_key) DO NOTHING RETURNING result_id`,
		receiptOperation, key, actor, digest).Scan(&out.ID)
	if errors.Is(err, sql.ErrNoRows) {
		var savedActor, savedDigest string
		var complete bool
		err = tx.QueryRowContext(ctx, `SELECT actor_id, request_digest, result_id, completed_at IS NOT NULL
			FROM command_receipts WHERE operation = $1 AND request_key = $2`, receiptOperation, key).
			Scan(&savedActor, &savedDigest, &out.ID, &complete)
		if err != nil {
			return out, false, err
		}
		if savedActor != actor || savedDigest != digest {
			return out, false, ErrReceiptKey
		}
		if !complete {
			return out, false, errors.New("incomplete stock receipt command")
		}
		return out, true, tx.Commit()
	}
	if err != nil {
		return out, false, err
	}
	if err := settings.LockConfiguration(ctx, tx, false); err != nil {
		return out, false, err
	}
	visibility, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		return out, false, err
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	arrival, err := input.validatePosting(visibility, now)
	if err != nil {
		return out, false, err
	}
	if err := lockReceiptProducts(ctx, tx, input); err != nil {
		return out, false, err
	}
	if input.SupplierID != "" {
		if err := catalogue.LockActiveSupplier(ctx, tx, input.SupplierID); err != nil {
			return out, false, err
		}
	}
	input.Rows = slices.Clone(input.Rows)
	if err := lockReceiptLocations(ctx, tx, visibility, input.Rows); err != nil {
		return out, false, err
	}
	if err := insertReceipt(ctx, tx, actor, out.ID, input, arrival, now); err != nil {
		return out, false, err
	}
	action := "stock_receipt_posted"
	if input.Kind == "opening" {
		action = "opening_stock_posted"
	}
	if err := database.Audit(ctx, tx, trace, action, &actor, "stock_receipt", &out.ID); err != nil {
		return out, false, err
	}
	err = database.ExpectOne(tx.ExecContext(ctx, `UPDATE command_receipts SET completed_at = clock_timestamp()
		WHERE operation = $1 AND request_key = $2 AND completed_at IS NULL`, receiptOperation, key))
	if err != nil {
		return out, false, err
	}
	return out, false, tx.Commit()
}

func (in ReceiptInput) validatePosting(v settings.Visibility, now time.Time) (time.Time, error) {
	arrival := now
	for _, field := range []struct{ key, value string }{
		{"supplier", in.SupplierID}, {"supplier_invoice_number", in.Invoice},
		{"supplier_billing_date", in.BillingDate}, {"received_at", in.Arrival},
	} {
		if field.value != "" && !v.Enabled(field.key) {
			return arrival, database.HiddenField(field.key)
		}
	}
	if in.Arrival != "" {
		var err error
		arrival, err = time.Parse(time.RFC3339Nano, in.Arrival)
		if err != nil || arrival.After(now) {
			return arrival, database.InvalidField("received_at")
		}
	}
	today := now.In(colombo).Format(time.DateOnly)
	if !v.Enabled("product_name") || !v.Enabled("received_quantity") || !v.Enabled("unit_purchase_cost") {
		return arrival, database.HiddenField("rows")
	}
	for i, row := range in.Rows {
		if row.Expiry != "" && row.Expiry <= today {
			return arrival, ReceiptRowError{i, ErrExpiredReceiptLot}
		}
		for _, field := range []struct{ key, value string }{
			{"batch_number", row.Number}, {"expiry_date", row.Expiry},
		} {
			if field.value != "" && !v.Enabled(field.key) {
				return arrival, ReceiptRowError{i, database.HiddenField(field.key)}
			}
		}
		if row.Condition != "saleable" && !v.Enabled("stock_condition") {
			return arrival, ReceiptRowError{i, database.HiddenField("stock_condition")}
		}
	}
	return arrival, nil
}

func lockReceiptProducts(ctx context.Context, tx *sql.Tx, input ReceiptInput) error {
	firstRows := make(map[string]int, len(input.Rows))
	for i, row := range input.Rows {
		if _, found := firstRows[row.ProductID]; !found {
			firstRows[row.ProductID] = i
		}
	}
	units := make(map[string]string, len(firstRows))
	for _, id := range slices.Sorted(maps.Keys(firstRows)) {
		var unit string
		err := tx.QueryRowContext(ctx, "SELECT unit_of_measure FROM products WHERE product_id = $1 FOR UPDATE", id).Scan(&unit)
		if errors.Is(err, sql.ErrNoRows) {
			return ReceiptRowError{firstRows[id], database.InvalidField("product_name")}
		}
		if err != nil {
			return err
		}
		if input.Kind == "opening" {
			var historical bool
			if err := tx.QueryRowContext(ctx, "SELECT catalogue_unit_locked($1)", id).Scan(&historical); err != nil {
				return err
			}
			if historical {
				return ReceiptRowError{firstRows[id], ErrOpeningAfterStock}
			}
		}
		units[id] = unit
	}
	for i, row := range input.Rows {
		if err := catalogue.ValidateQuantity(units[row.ProductID], row.Quantity, "received_quantity", false); err != nil {
			return ReceiptRowError{i, err}
		}
	}
	return nil
}

func lockReceiptLocations(ctx context.Context, tx *sql.Tx, v settings.Visibility, rows []ReceiptRowInput) error {
	firstRows := make(map[string]int, len(rows))
	for i := range rows {
		if rows[i].LocationID == "" || !v.Enabled("storage_location") {
			rows[i].LocationID = DefaultLocationID
		}
		if _, found := firstRows[rows[i].LocationID]; !found {
			firstRows[rows[i].LocationID] = i
		}
	}
	for _, id := range slices.Sorted(maps.Keys(firstRows)) {
		var active bool
		err := tx.QueryRowContext(ctx, `SELECT location_status = 'active' FROM stock_locations
			WHERE storage_location_id = $1 FOR SHARE`, id).Scan(&active)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !active {
			return ReceiptRowError{firstRows[id], database.InvalidField("storage_location")}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func insertReceipt(ctx context.Context, tx *sql.Tx, actor, id string, input ReceiptInput, arrival, now time.Time) error {
	if err := database.ExpectOne(tx.ExecContext(ctx, `INSERT INTO stock_receipts
		(stock_receipt_id, supplier_id, supplier_invoice_number, supplier_billing_date, received_at)
		VALUES ($1, nullif($2, '')::uuid, nullif($3, ''), nullif($4, '')::date, $5)`,
		id, input.SupplierID, input.Invoice, input.BillingDate, arrival)); err != nil {
		return err
	}
	batches := make([]string, len(input.Rows))
	for i, row := range input.Rows {
		if err := tx.QueryRowContext(ctx, `INSERT INTO stock_batches
			(stock_receipt_id, product_id, batch_number, expiry_date, received_quantity, unit_purchase_cost)
			VALUES ($1, $2, nullif($3, ''), nullif($4, '')::date, $5, $6) RETURNING batch_id`,
			id, row.ProductID, row.Number, row.Expiry, row.Quantity, row.Cost).Scan(&batches[i]); err != nil {
			return err
		}
	}
	movement := "receipt"
	if input.Kind == "opening" {
		movement = "opening"
	}
	reference := fmt.Sprintf("%s:%s", movement, id)
	for i, row := range input.Rows {
		if err := database.ExpectOne(tx.ExecContext(ctx, `INSERT INTO stock_balances
			(product_id, batch_id, storage_location_id, stock_condition, on_hand_quantity, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			row.ProductID, batches[i], row.LocationID, row.Condition, row.Quantity, now)); err != nil {
			return err
		}
		if err := database.ExpectOne(tx.ExecContext(ctx, `INSERT INTO stock_movements
			(movement_date_and_time, movement_type, product_id, batch_id, storage_location_id, stock_condition,
			 quantity_before, quantity_change, quantity_after, unit_cost, reference_number, reason, admin_id)
			VALUES ($1, $2, $3, $4, $5, $6, 0, $7, $7, $8, $9, nullif($10, ''), $11)`,
			now, movement, row.ProductID, batches[i], row.LocationID, row.Condition, row.Quantity,
			row.Cost, reference, input.Verification, actor)); err != nil {
			return err
		}
	}
	return nil
}
