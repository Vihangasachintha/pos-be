package sales

import (
	"context"
	"database/sql"
	"errors"
	"math/big"
	"slices"
	"strings"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/database"
)

var (
	ErrRefundLimit     = errors.New("refund exceeds remaining entitlement")
	ErrRefundState     = errors.New("refund settlement state changed")
	ErrRefundReference = errors.New("refund reference conflicts")
)

type ReturnLine struct {
	ID          string `json:"sale_item_id"`
	Quantity    string `json:"returned_quantity"`
	Restock     string `json:"restocked_quantity"`
	Disposition string `json:"disposition"`
}

type RefundTender struct {
	Payment   string `json:"payment_id"`
	Amount    string `json:"refund_amount"`
	Reference string `json:"refund_reference,omitempty"`
	Status    string `json:"refund_status"`
}

type RefundInput struct {
	Reason string         `json:"reason"`
	Lines  []ReturnLine   `json:"lines"`
	Legs   []RefundTender `json:"legs"`
}

type CreditLine struct {
	ReturnLine
	Amount string `json:"refunded_line_amount"`
	Tax    string `json:"refunded_tax_amount"`
}

type RefundQuote struct {
	Amount string       `json:"refund_amount"`
	Tax    string       `json:"refunded_tax_amount"`
	Lines  []CreditLine `json:"lines"`
}

type lineEntitlement struct {
	ID, unit, sold, original, originalTax, quantity, remaining, tax string
}

// A group with any nonfailed leg keeps its original physical allocation and
// planned line value until it settles. Failed tender capacity itself is released.
// Each payment is one slot. A replacement retains that slot's exact allocation.
const refundSlots = `
	SELECT DISTINCT ON (r.refund_group_id,r.payment_id) r.*
	FROM refunds r
	WHERE r.transaction_id = $1 AND EXISTS (
		SELECT FROM refunds a WHERE a.refund_group_id = r.refund_group_id AND a.refund_status <> 'failed')
	ORDER BY r.refund_group_id,r.payment_id,(r.refund_status = 'failed'),r.refund_id`

func refundEntitlements(ctx context.Context, tx *sql.Tx, saleID string) ([]lineEntitlement, error) {
	rows, err := tx.QueryContext(ctx, `WITH slots AS (`+refundSlots+`), reserved AS (
		SELECT i.sale_item_id, sum(i.refunded_line_amount) AS value, sum(i.refunded_tax_amount) AS tax
		FROM slots s JOIN refund_items i USING (refund_id) GROUP BY i.sale_item_id
	), quantities AS (
		SELECT i.sale_item_id,sum(i.returned_quantity) AS quantity FROM refund_items i JOIN refunds a USING (refund_id)
		WHERE a.transaction_id = $1 AND a.refund_id = a.refund_group_id
		  AND EXISTS (SELECT FROM slots s WHERE s.refund_group_id = a.refund_id)
		GROUP BY i.sale_item_id
	)
	SELECT i.sale_item_id,i.unit_of_measure,i.quantity::text,i.line_total::text,i.tax_amount::text,
		(i.quantity-coalesce(q.quantity,0))::text,(i.line_total-coalesce(r.value,0))::text,
		(i.tax_amount-coalesce(r.tax,0))::text
	FROM sale_items i LEFT JOIN reserved r USING (sale_item_id) LEFT JOIN quantities q USING (sale_item_id)
	WHERE i.transaction_id = $1 ORDER BY i.sale_item_id`, saleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []lineEntitlement
	for rows.Next() {
		var row lineEntitlement
		if err := rows.Scan(&row.ID, &row.unit, &row.sold, &row.original, &row.originalTax, &row.quantity, &row.remaining, &row.tax); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func normalizeRefundLines(lines []ReturnLine) ([]ReturnLine, error) {
	if len(lines) == 0 || len(lines) > MaxItems {
		return nil, database.InvalidField("lines")
	}
	lines = slices.Clone(lines)
	seen := make(map[string]bool, len(lines))
	for i := range lines {
		line := &lines[i]
		line.ID = strings.ToLower(line.ID)
		if !UUID.MatchString(line.ID) || seen[line.ID] {
			return nil, database.InvalidField("sale_item_id")
		}
		seen[line.ID] = true
		if err := catalogue.ValidateQuantity("kg", line.Quantity, "returned_quantity", false); err != nil {
			return nil, err
		}
		if err := catalogue.ValidateQuantity("kg", line.Restock, "restocked_quantity", true); err != nil {
			return nil, err
		}
		q, restock := scaled(line.Quantity, 6), scaled(line.Restock, 6)
		if restock > q || (line.Disposition != "held" && line.Disposition != "damaged") {
			return nil, database.InvalidField("restocked_quantity")
		}
		line.Quantity, line.Restock = refundQuantity(q), refundQuantity(restock)
	}
	slices.SortFunc(lines, func(a, b ReturnLine) int { return strings.Compare(a.ID, b.ID) })
	return lines, nil
}

func refundQuantity(q int64) string {
	return new(big.Rat).SetFrac64(q, quantityScale).FloatString(6)
}

func refundPortion(value, count, whole int64) int64 {
	var numer, denom big.Int
	numer.Mul(big.NewInt(value), big.NewInt(count))
	numer.Add(&numer, big.NewInt(whole/2))
	return numer.Quo(&numer, denom.SetInt64(whole)).Int64()
}

func quoteRefund(lines []ReturnLine, entitlements []lineEntitlement) (RefundQuote, error) {
	out := RefundQuote{Lines: []CreditLine{}}
	var value, tax int64
	for _, line := range lines {
		i, ok := slices.BinarySearchFunc(entitlements, line.ID, func(e lineEntitlement, id string) int {
			return strings.Compare(e.ID, id)
		})
		if !ok {
			return out, database.InvalidField("sale_item_id")
		}
		source := entitlements[i]
		q, restock := scaled(line.Quantity, 6), scaled(line.Restock, 6)
		if source.unit == "piece" && (q%quantityScale != 0 || restock%quantityScale != 0) {
			return out, database.InvalidField("returned_quantity")
		}
		available := scaled(source.quantity, 6)
		if q > available {
			return out, ErrRefundLimit
		}
		lineTax := scaled(source.tax, 2)
		merchandise := scaled(source.remaining, 2) - lineTax
		if q < available {
			sold := scaled(source.sold, 6)
			originalTax := scaled(source.originalTax, 2)
			lineTax = min(lineTax, refundPortion(originalTax, q, sold))
			merchandise = min(merchandise, refundPortion(scaled(source.original, 2)-originalTax, q, sold))
		}
		lineValue := merchandise + lineTax
		value += lineValue
		tax += lineTax
		out.Lines = append(out.Lines, CreditLine{line, amount(lineValue), amount(lineTax)})
	}
	if value == 0 {
		return out, ErrRefundLimit
	}
	out.Amount, out.Tax = amount(value), amount(tax)
	return out, nil
}

func (s Service) PreviewRefund(ctx context.Context, saleID string, lines []ReturnLine) (RefundQuote, error) {
	lines, err := normalizeRefundLines(lines)
	if err != nil {
		return RefundQuote{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return RefundQuote{}, err
	}
	defer tx.Rollback()
	if err := refundSale(ctx, tx, saleID, false); err != nil {
		return RefundQuote{}, err
	}
	entitlements, err := refundEntitlements(ctx, tx, saleID)
	if err != nil {
		return RefundQuote{}, err
	}
	out, err := quoteRefund(lines, entitlements)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func refundSale(ctx context.Context, tx *sql.Tx, id string, lock bool) error {
	query := `SELECT sale_status FROM sales WHERE transaction_id = $1`
	if lock {
		query += " FOR UPDATE"
	}
	var status string
	err := tx.QueryRowContext(ctx, query, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return database.ErrNotFound
	}
	if err == nil && status != "posted" {
		return ErrSaleState
	}
	return err
}
