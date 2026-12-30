package inventory

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/database"
)

type IssueRequest struct {
	ProductID string
	Quantity  string
}

// IssueAllocation describes one sale-item batch split. The caller stores LineID
// on its sale item and retains the movement IDs for physical returns.
type IssueAllocation struct {
	RequestIndex                         int
	LineID, ProductID, BatchID, UnitCost string
	Quantity                             string
	Movements                            []StockAllocation
}

type StockAllocation struct {
	MovementID, LocationID, Quantity, UnitCost string
}

type ReturnRequest struct {
	OriginalMovementID, SaleID, SaleLineID string
	Quantity, Condition, LocationID        string
	Inspected                              bool
	// HoldIfUnavailable permits a deferred refund to route an inspected return
	// to held stock if the original lot becomes ineligible before settlement.
	HoldIfUnavailable bool
}

type ReturnAllocation struct {
	StockAllocation
	ProductID, BatchID, Condition string
}

type stockProduct struct{ unit, status string }

func lockStockProducts(ctx context.Context, tx *sql.Tx, products map[string]stockProduct) error {
	ids := slices.Sorted(maps.Keys(products))
	rows, err := tx.QueryContext(ctx, `SELECT product_id,unit_of_measure,product_status FROM products
		WHERE product_id = ANY($1::text[]::uuid[]) ORDER BY product_id FOR UPDATE`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	found := 0
	for rows.Next() {
		var id string
		var product stockProduct
		if err := rows.Scan(&id, &product.unit, &product.status); err != nil {
			return err
		}
		products[id] = product
		found++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if found != len(ids) {
		return database.ErrNotFound
	}
	return nil
}

// Issue joins the caller's transaction. The caller authenticates the actor,
// claims its sales command and rolls back the entire transaction on any error.
// Pass a trusted posting instant captured after coordinating sales locks, or
// zero to sample the clock after inventory locks are acquired.
func (s Service) Issue(ctx context.Context, tx *sql.Tx, actor, trace, saleID string, at time.Time, lines []IssueRequest) ([]IssueAllocation, error) {
	if !receiptUUID.MatchString(saleID) || len(lines) == 0 || len(lines) > 500 {
		return nil, database.InvalidField("sale_id")
	}
	saleID = strings.ToLower(saleID)
	lines = slices.Clone(lines)
	products := make(map[string]stockProduct)
	for i := range lines {
		line := &lines[i]
		line.ProductID = strings.ToLower(line.ProductID)
		if !receiptUUID.MatchString(line.ProductID) {
			return nil, database.InvalidField("product_id")
		}
		products[line.ProductID] = stockProduct{}
	}
	if err := lockStockProducts(ctx, tx, products); err != nil {
		return nil, err
	}
	if at.IsZero() {
		at = time.Now()
	}
	at = at.UTC().Truncate(time.Microsecond)
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM stock_movements
		WHERE movement_type = 'sale' AND reference_number LIKE $1)`, "sale:"+saleID+":%").Scan(&exists); err != nil {
		return nil, err
	}
	if exists {
		return nil, ErrLedgerConflict
	}
	var out []IssueAllocation
	for index, line := range lines {
		if err := catalogue.ValidateQuantity(products[line.ProductID].unit, line.Quantity, "quantity", false); err != nil {
			return nil, err
		}
		changes, err := issueChanges(ctx, tx, line.ProductID, quantityUnits(line.Quantity), at)
		if err != nil {
			return nil, err
		}
		var allocation *IssueAllocation
		for _, change := range changes {
			if allocation == nil || allocation.BatchID != change.Batch {
				randomID := [16]byte{}
				rand.Read(randomID[:])
				randomID[6] = randomID[6]&0x0f | 0x40
				randomID[8] = randomID[8]&0x3f | 0x80
				lineID := fmt.Sprintf("%x-%x-%x-%x-%x", randomID[:4], randomID[4:6], randomID[6:8], randomID[8:10], randomID[10:])
				out = append(out, IssueAllocation{RequestIndex: index, LineID: lineID, ProductID: line.ProductID,
					BatchID: change.Batch, UnitCost: change.Cost, Quantity: "0"})
				allocation = &out[len(out)-1]
			}
			id, err := writeLedgerChange(ctx, tx, change, at, "sale", "sale:"+saleID+":"+allocation.LineID, "", "", actor)
			if err != nil {
				return nil, err
			}
			quantity := decimalQuantity(-change.Delta)
			allocation.Quantity = decimalQuantity(quantityUnits(allocation.Quantity) - change.Delta)
			allocation.Movements = append(allocation.Movements, StockAllocation{id, change.Location, quantity, change.Cost})
		}
	}
	if err := database.Audit(ctx, tx, trace, "stock_issued", &actor, "sale", &saleID); err != nil {
		return nil, err
	}
	return out, nil
}

func issueChanges(ctx context.Context, tx *sql.Tx, product string, remaining int64, at time.Time) ([]ledgerChange, error) {
	// Product locks serialize all participating writers. Select and lock the
	// allocation buckets in a deterministic FEFO order within that product.
	rows, err := tx.QueryContext(ctx, `SELECT b.batch_id,b.storage_location_id,b.on_hand_quantity::text,b.updated_at,
		l.unit_purchase_cost::text FROM stock_balances b JOIN stock_batches l USING (batch_id,product_id)
		JOIN stock_receipts r USING (stock_receipt_id) JOIN products p ON p.product_id = b.product_id
		WHERE b.product_id = $1 AND stock_is_available(p.product_status,b.stock_condition,b.on_hand_quantity,l.expiry_date,$2::date)
		ORDER BY l.expiry_date NULLS LAST,r.received_at,l.batch_id,b.storage_location_id FOR UPDATE OF b`,
		product, at.In(colombo).Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var changes []ledgerChange
	for remaining > 0 && rows.Next() {
		change := ledgerChange{bucket: bucket{Product: product, Condition: "saleable"}}
		var quantity string
		if err := rows.Scan(&change.Batch, &change.Location, &quantity, &change.Before.Updated, &change.Cost); err != nil {
			return nil, err
		}
		change.Before.Quantity = quantityUnits(quantity)
		take := min(change.Before.Quantity, remaining)
		change.Delta = -take
		remaining -= take
		changes = append(changes, change)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if remaining != 0 {
		return nil, ErrInsufficientStock
	}
	return changes, nil
}

type issuedStock struct {
	product, batch, location, cost, quantity string
	expiry                                   *string
}

// Return joins the caller's refund transaction after it locks and verifies the
// original sale lines. Each input covers goods physically received from one
// issue movement. The caller owns refund value, settlement and command replay.
func (s Service) Return(ctx context.Context, tx *sql.Tx, actor, trace, refundID string, at time.Time, lines []ReturnRequest) ([]ReturnAllocation, error) {
	if !receiptUUID.MatchString(refundID) || len(lines) == 0 {
		return nil, database.InvalidField("refund_id")
	}
	refundID = strings.ToLower(refundID)
	products := make(map[string]stockProduct)
	originals := make(map[string]issuedStock)
	conditions := make(map[[2]string]bool)
	split := make(map[string]bool)
	for _, line := range lines {
		if !receiptUUID.MatchString(line.OriginalMovementID) || !receiptUUID.MatchString(line.SaleID) ||
			!receiptUUID.MatchString(line.SaleLineID) {
			return nil, database.InvalidField("original_movement_id")
		}
		id := strings.ToLower(line.OriginalMovementID)
		key := [2]string{id, line.Condition}
		if conditions[key] {
			return nil, database.InvalidField("original_movement_id")
		}
		conditions[key] = true
		if _, found := originals[id]; found {
			split[id] = true
			continue
		}
		var original issuedStock
		err := tx.QueryRowContext(ctx, `SELECT m.product_id,m.batch_id,m.storage_location_id,m.unit_cost::text,
			(-m.quantity_change)::text,to_char(b.expiry_date,'YYYY-MM-DD') FROM stock_movements m
			JOIN stock_batches b USING (batch_id,product_id)
			WHERE m.movement_id = $1 AND m.movement_type = 'sale' AND m.quantity_change < 0 AND m.reference_number = $2`,
			id, "sale:"+strings.ToLower(line.SaleID)+":"+strings.ToLower(line.SaleLineID)).
			Scan(&original.product, &original.batch, &original.location, &original.cost, &original.quantity, &original.expiry)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, database.ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		originals[id], products[original.product] = original, stockProduct{}
	}
	if err := lockStockProducts(ctx, tx, products); err != nil {
		return nil, err
	}
	if at.IsZero() {
		at = time.Now()
	}
	at = at.UTC().Truncate(time.Microsecond)
	out := make([]ReturnAllocation, 0, len(lines))
	for _, line := range lines {
		id := strings.ToLower(line.OriginalMovementID)
		original := originals[id]
		product := products[original.product]
		if err := catalogue.ValidateQuantity(product.unit, line.Quantity, "quantity", false); err != nil {
			return nil, err
		}
		today := at.In(colombo).Format(time.DateOnly)
		condition := line.Condition
		if !validCondition(condition) || condition == "saleable" && !line.Inspected {
			return nil, database.InvalidField("stock_condition")
		}
		if condition == "saleable" && (product.status != "active" || original.expiry != nil && *original.expiry <= today) {
			if !line.HoldIfUnavailable {
				return nil, database.InvalidField("stock_condition")
			}
			condition = "held"
		}
		reference := "refund:" + refundID + ":issue:" + id
		if split[id] {
			reference += ":" + line.Condition
		}
		var remaining string
		var duplicate bool
		err := tx.QueryRowContext(ctx, `SELECT ($1::numeric - coalesce(sum(quantity_change),0))::text,
			coalesce(bool_or(reference_number = $2),false) FROM stock_movements
			WHERE movement_type = 'return' AND split_part(reference_number, ':', 4) = $3`,
			original.quantity, reference, id).Scan(&remaining, &duplicate)
		if err != nil {
			return nil, err
		}
		amount := quantityUnits(line.Quantity)
		if duplicate || amount > quantityUnits(remaining) {
			return nil, ErrLedgerConflict
		}
		location := strings.ToLower(line.LocationID)
		if location == "" {
			location = original.location
		}
		if !receiptUUID.MatchString(location) {
			return nil, database.InvalidField("storage_location")
		}
		if err := lockActiveLocation(ctx, tx, location); err != nil {
			if !line.HoldIfUnavailable || line.LocationID != "" || !errors.Is(err, database.InvalidField("storage_location")) {
				return nil, err
			}
			location = DefaultLocationID
			if err := lockActiveLocation(ctx, tx, location); err != nil {
				return nil, err
			}
		}
		key := bucket{original.product, original.batch, location, condition}
		state, err := readBucket(ctx, tx, key, true)
		if err != nil {
			return nil, err
		}
		reason := "customer_return"
		if line.Inspected {
			reason = "customer_return_inspected"
		}
		movement, err := writeLedgerChange(ctx, tx, ledgerChange{key, state, amount, original.cost}, at,
			"return", reference, reason, "", actor)
		if err != nil {
			return nil, err
		}
		out = append(out, ReturnAllocation{StockAllocation{movement, location, decimalQuantity(amount), original.cost},
			original.product, original.batch, condition})
	}
	if err := database.Audit(ctx, tx, trace, "stock_returned", &actor, "refund", &refundID); err != nil {
		return nil, err
	}
	return out, nil
}
