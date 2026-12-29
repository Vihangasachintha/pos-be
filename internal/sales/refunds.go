package sales

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"

	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/inventory"
)

type RefundLeg struct {
	ID string `json:"refund_id"`
	RefundTender
	Method string `json:"refund_method"`
}

type RefundResult struct {
	Group  string      `json:"refund_group_id"`
	Status string      `json:"refund_status"`
	Quote  RefundQuote `json:"quote"`
	Legs   []RefundLeg `json:"legs"`
}

type Settlement struct {
	Status    string `json:"refund_status"`
	Reference string `json:"refund_reference,omitempty"`
}

func normalizeTender(leg RefundTender) bool {
	return UUID.MatchString(leg.Payment) && money.MatchString(leg.Amount) && leg.Amount != "0.00" &&
		(leg.Status == "confirmed" || leg.Status == "pending") &&
		(leg.Reference == "" || len(leg.Reference) <= 120 && reference.MatchString(leg.Reference))
}

func (s Service) ReserveRefund(ctx context.Context, actor, trace, key, saleID string, in RefundInput) (RefundResult, bool, error) {
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" || utf8.RuneCountInString(in.Reason) > 500 || strings.ContainsRune(in.Reason, 0) {
		return RefundResult{}, false, database.InvalidField("reason")
	}
	var err error
	in.Lines, err = normalizeRefundLines(in.Lines)
	if err != nil {
		return RefundResult{}, false, err
	}
	if len(in.Legs) == 0 || len(in.Legs) > MaxPayments {
		return RefundResult{}, false, database.InvalidField("legs")
	}
	in.Legs = slices.Clone(in.Legs)
	seen := make(map[string]bool, len(in.Legs))
	for i := range in.Legs {
		leg := &in.Legs[i]
		leg.Payment = strings.ToLower(leg.Payment)
		if !normalizeTender(*leg) || seen[leg.Payment] {
			return RefundResult{}, false, database.InvalidField("legs")
		}
		seen[leg.Payment] = true
	}
	input := struct {
		SaleID string
		Input  RefundInput
	}{saleID, in}
	return database.RunCommand(ctx, s.db, "reserve_refund", actor, key, input, func(tx *sql.Tx, group string) (RefundResult, string, error) {
		out, err := s.reserveRefund(ctx, tx, actor, trace, saleID, group, in)
		return out, group, err
	})
}

func (s Service) reserveRefund(ctx context.Context, tx *sql.Tx, actor, trace, saleID, group string, in RefundInput) (RefundResult, error) {
	out := RefundResult{Group: group, Status: "pending", Legs: []RefundLeg{}}
	if err := refundSale(ctx, tx, saleID, true); err != nil {
		return out, err
	}
	entitlements, err := refundEntitlements(ctx, tx, saleID)
	if err != nil {
		return out, err
	}
	out.Quote, err = quoteRefund(in.Lines, entitlements)
	if err != nil {
		return out, err
	}
	unfunded := scaled(out.Quote.Amount, 2)
	for _, leg := range in.Legs {
		unfunded -= scaled(leg.Amount, 2)
		if unfunded < 0 {
			return out, ErrRefundLimit
		}
	}
	if unfunded != 0 {
		return out, ErrRefundLimit
	}
	// Lock and validate every original tender before inserting any reservation.
	methods := make(map[string]string, len(in.Legs))
	sorted := slices.Clone(in.Legs)
	slices.SortFunc(sorted, func(a, b RefundTender) int { return strings.Compare(a.Payment, b.Payment) })
	for _, leg := range sorted {
		method, capacity, err := refundPayment(ctx, tx, saleID, leg.Payment)
		if err != nil {
			return out, err
		}
		if err := validateRefundFunding(leg, method, capacity); err != nil {
			return out, err
		}
		methods[leg.Payment] = method
	}
	at := s.now().UTC().Truncate(time.Microsecond)
	for i, leg := range in.Legs {
		var id string
		if i == 0 {
			id = group
		}
		item, err := insertRefundLeg(ctx, tx, saleID, group, id, in.Reason, methods[leg.Payment], at, leg)
		if err != nil {
			return out, err
		}
		out.Legs = append(out.Legs, item)
	}
	if err := allocateRefund(ctx, tx, out); err != nil {
		return out, err
	}
	if err := s.finishRefund(ctx, tx, actor, trace, at, out.Quote, &out); err != nil {
		return out, err
	}
	return out, database.Audit(ctx, tx, trace, "refund_reserved", &actor, "refund", &group)
}

func refundPayment(ctx context.Context, tx *sql.Tx, saleID, paymentID string) (string, int64, error) {
	var method, cap string
	err := tx.QueryRowContext(ctx, `SELECT p.payment_method,(p.payment_amount - coalesce((
		SELECT sum(r.refund_amount) FROM refunds r WHERE r.payment_id = p.payment_id AND r.refund_status <> 'failed'),0))::text
		FROM sale_payments p WHERE p.transaction_id = $1 AND p.payment_id = $2 AND p.payment_status = 'confirmed'
		FOR UPDATE OF p`, saleID, paymentID).Scan(&method, &cap)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, database.InvalidField("payment_id")
	}
	if err != nil {
		return "", 0, err
	}
	return method, scaled(cap, 2), nil
}

func validateRefundFunding(leg RefundTender, method string, capacity int64) error {
	if method == "cash" && (leg.Reference != "" || leg.Status != "confirmed") || method != "cash" && leg.Reference == "" {
		return database.InvalidField("refund_reference")
	}
	if scaled(leg.Amount, 2) > capacity {
		return ErrRefundLimit
	}
	return nil
}

func insertRefundLeg(ctx context.Context, tx *sql.Tx, saleID, group, id, reason, method string, at time.Time, leg RefundTender) (RefundLeg, error) {
	out := RefundLeg{RefundTender: leg, Method: method}
	err := tx.QueryRowContext(ctx, `INSERT INTO refunds (refund_id,transaction_id,payment_id,refund_group_id,
		refund_date_and_time,refund_amount,refund_method,refund_reference,refund_status,refund_reason)
		VALUES (coalesce(nullif($1,'')::uuid,gen_random_uuid()),$2,$3,$4,$5,$6,$7,nullif($8,''),$9,$10)
		RETURNING refund_id`, id, saleID, leg.Payment, group, at, leg.Amount, method, leg.Reference, leg.Status, reason).Scan(&out.ID)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.ConstraintName == "refund_reference_unique" {
		err = ErrRefundReference
	}
	return out, err
}

func allocateRefund(ctx context.Context, tx *sql.Tx, out RefundResult) error {
	capacity := make([]int64, len(out.Legs))
	for i, leg := range out.Legs {
		capacity[i] = scaled(leg.Amount, 2)
	}
	for _, line := range out.Quote.Lines {
		value, tax := scaled(line.Amount, 2), scaled(line.Tax, 2)
		for i := range out.Legs {
			take := min(value, capacity[i])
			var part int64
			if take > 0 {
				part = refundPortion(tax, take, value)
			}
			q, restock := "0", "0"
			if i == 0 {
				q, restock = line.Quantity, line.Restock
			}
			if take > 0 || i == 0 {
				if err := database.ExpectOne(tx.ExecContext(ctx, `INSERT INTO refund_items
					(refund_id,sale_item_id,returned_quantity,restocked_quantity,refunded_line_amount,refunded_tax_amount)
					VALUES ($1,$2,$3,$4,$5,$6)`, out.Legs[i].ID, line.ID, q, restock, amount(take), amount(part))); err != nil {
					return err
				}
			}
			capacity[i] -= take
			value, tax = value-take, tax-part
			if value == 0 {
				break
			}
		}
	}
	return nil
}

func (s Service) ResolveRefund(ctx context.Context, actor, trace, key, saleID, legID string, change Settlement) (RefundResult, bool, error) {
	replace := change.Reference != ""
	if (change.Status != "confirmed" && change.Status != "failed" && !(replace && change.Status == "pending")) ||
		replace && (change.Status == "failed" || len(change.Reference) > 120 || !reference.MatchString(change.Reference)) {
		return RefundResult{}, false, database.InvalidField("refund_status")
	}
	op := "settle_refund"
	if replace {
		op = "replace_refund"
	}
	input := struct {
		Sale, Leg string
		Change    Settlement
	}{saleID, legID, change}
	return database.RunCommand(ctx, s.db, op, actor, key, input, func(tx *sql.Tx, _ string) (RefundResult, string, error) {
		out, id, err := s.resolveRefund(ctx, tx, actor, trace, saleID, legID, change, replace)
		return out, id, err
	})
}

func (s Service) resolveRefund(ctx context.Context, tx *sql.Tx, actor, trace, saleID, legID string, change Settlement, replace bool) (RefundResult, string, error) {
	var out RefundResult
	if err := refundSale(ctx, tx, saleID, true); err != nil {
		return out, "", err
	}
	var leg RefundLeg
	var reason string
	leg.ID = legID
	err := tx.QueryRowContext(ctx, `SELECT refund_group_id,payment_id,refund_amount::text,refund_method,
		coalesce(refund_reference,''),refund_status,refund_reason FROM refunds WHERE transaction_id = $1 AND refund_id = $2 FOR UPDATE`,
		saleID, legID).Scan(&out.Group, &leg.Payment, &leg.Amount, &leg.Method, &leg.Reference, &leg.Status, &reason)
	if errors.Is(err, sql.ErrNoRows) {
		return out, "", database.ErrNotFound
	}
	if err != nil {
		return out, "", err
	}
	method, capacity, err := refundPayment(ctx, tx, saleID, leg.Payment)
	if err != nil {
		return out, "", err
	}
	at := s.now().UTC().Truncate(time.Microsecond)
	if replace {
		var activeGroup, activeSlot bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM refunds WHERE refund_group_id = $1 AND refund_status <> 'failed'),
			EXISTS(SELECT FROM refunds WHERE refund_group_id = $1 AND payment_id = $2 AND refund_status <> 'failed')`,
			out.Group, leg.Payment).Scan(&activeGroup, &activeSlot)
		if err != nil {
			return out, "", err
		}
		if leg.Status != "failed" || !activeGroup || activeSlot {
			return out, "", ErrRefundState
		}
		leg.Status, leg.Reference = change.Status, change.Reference
		if err := validateRefundFunding(leg.RefundTender, method, capacity); err != nil {
			return out, "", err
		}
		leg, err = insertRefundLeg(ctx, tx, saleID, out.Group, "", reason, method, at, leg.RefundTender)
		if err != nil {
			return out, "", err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO refund_items
			(refund_id,sale_item_id,returned_quantity,restocked_quantity,refunded_line_amount,refunded_tax_amount)
			SELECT $1,sale_item_id,0,0,refunded_line_amount,refunded_tax_amount FROM refund_items WHERE refund_id = $2
			AND refunded_line_amount > 0`, leg.ID, legID); err != nil {
			return out, "", err
		}
	} else {
		if leg.Status != "pending" {
			return out, "", ErrRefundState
		}
		if err := database.ExpectOne(tx.ExecContext(ctx, `UPDATE refunds SET refund_status = $2, refund_date_and_time = $3
			WHERE refund_id = $1 AND refund_status = 'pending'`, legID, change.Status, at)); err != nil {
			return out, "", err
		}
		leg.Status = change.Status
	}
	var payload []byte
	if err := tx.QueryRowContext(ctx, `SELECT result_payload FROM command_receipts
		WHERE operation = 'reserve_refund' AND result_id = $1`, out.Group).Scan(&payload); err != nil {
		return out, "", err
	}
	var original RefundResult
	if err := json.Unmarshal(payload, &original); err != nil {
		return out, "", err
	}
	out.Quote, out.Legs = original.Quote, []RefundLeg{leg}
	if err := s.finishRefund(ctx, tx, actor, trace, at, original.Quote, &out); err != nil {
		return out, "", err
	}
	return out, leg.ID, database.Audit(ctx, tx, trace, "refund_settlement_recorded", &actor, "refund", &leg.ID)
}

func (s Service) finishRefund(ctx context.Context, tx *sql.Tx, actor, trace string, at time.Time, quote RefundQuote, out *RefundResult) error {
	var funded string
	var active bool
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(refund_amount) FILTER (WHERE refund_status = 'confirmed'),0.00)::text,
		bool_or(refund_status <> 'failed') FROM refunds WHERE refund_group_id = $1`, out.Group).Scan(&funded, &active); err != nil {
		return err
	}
	out.Status = "pending"
	if !active {
		out.Status = "failed"
	}
	if funded != quote.Amount {
		return nil
	}
	out.Status = "confirmed"
	return s.returnRefundStock(ctx, tx, actor, trace, at, out)
}

func (s Service) returnRefundStock(ctx context.Context, tx *sql.Tx, actor, trace string, at time.Time, out *RefundResult) error {
	rows, err := tx.QueryContext(ctx, `SELECT i.sale_item_id,i.transaction_id,m.movement_id,
		(-m.quantity_change - coalesce((SELECT sum(r.quantity_change) FROM stock_movements r
			WHERE r.movement_type = 'return' AND split_part(r.reference_number,':',4) = m.movement_id::text),0))::text
		FROM refund_items ri JOIN sale_items i USING (sale_item_id)
		JOIN stock_movements m ON m.reference_number = 'sale:' || i.transaction_id || ':' || i.sale_item_id
		WHERE ri.refund_id = $1 AND ri.returned_quantity > 0 AND m.movement_type = 'sale'
		ORDER BY i.sale_item_id,m.storage_location_id,m.movement_id`, out.Group)
	if err != nil {
		return err
	}
	defer rows.Close()
	todo := make(map[string][2]int64, len(out.Quote.Lines))
	disposition := make(map[string]string, len(out.Quote.Lines))
	for _, line := range out.Quote.Lines {
		r := scaled(line.Restock, 6)
		todo[line.ID] = [2]int64{r, scaled(line.Quantity, 6) - r}
		disposition[line.ID] = line.Disposition
	}
	var requests []inventory.ReturnRequest
	for rows.Next() {
		var line, sale, issue, quantity string
		if err := rows.Scan(&line, &sale, &issue, &quantity); err != nil {
			return err
		}
		remaining, qty := todo[line], scaled(quantity, 6)
		for i, condition := range []string{"saleable", disposition[line]} {
			take := min(qty, remaining[i])
			if take == 0 {
				continue
			}
			requests = append(requests, inventory.ReturnRequest{OriginalMovementID: issue, SaleID: sale, SaleLineID: line,
				Quantity: refundQuantity(take), Condition: condition, Inspected: true, HoldIfUnavailable: true})
			remaining[i], qty = remaining[i]-take, qty-take
		}
		todo[line] = remaining
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, left := range todo {
		if left != [2]int64{} {
			return ErrRefundState
		}
	}
	allocations, err := s.inventory.Return(ctx, tx, actor, trace, out.Group, at, requests)
	if err != nil {
		return err
	}
	restocked := make(map[string]int64, len(todo))
	for i, a := range allocations {
		if a.Condition == "saleable" {
			restocked[requests[i].SaleLineID] += scaled(a.Quantity, 6)
		}
	}
	out.Quote.Lines = slices.Clone(out.Quote.Lines)
	for i, line := range out.Quote.Lines {
		actual := refundQuantity(restocked[line.ID])
		if actual == line.Restock {
			continue
		}
		if err := database.ExpectOne(tx.ExecContext(ctx, `UPDATE refund_items SET restocked_quantity = $3
			WHERE refund_id = $1 AND sale_item_id = $2`, out.Group, line.ID, actual)); err != nil {
			return err
		}
		out.Quote.Lines[i].Restock = actual
	}
	return nil
}
