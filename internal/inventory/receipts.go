package inventory

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/settings"
)

type ReceiptHeader struct {
	ID           string     `json:"id"`
	Kind         string     `json:"kind"`
	SupplierID   *string    `json:"supplier_id,omitempty"`
	Supplier     *string    `json:"supplier_name,omitempty"`
	Invoice      *string    `json:"supplier_invoice_number,omitempty"`
	BillingDate  *string    `json:"supplier_billing_date,omitempty"`
	ReceivedAt   *time.Time `json:"received_at,omitempty"`
	Verification *string    `json:"verification_reference,omitempty"`
}

type ReceiptDetail struct {
	ReceiptHeader
	Rows []ReceiptBatch `json:"rows"`
}

type ReceiptSummary struct {
	ReceiptHeader
	BatchCount int `json:"batch_count"`
}

type ReceiptPage struct {
	Items []ReceiptSummary `json:"items"`
	Next  *string          `json:"next_cursor"`
}

type ReceiptBatch struct {
	ID             string            `json:"batch_id"`
	ProductID      *string           `json:"product_id,omitempty"`
	Product        *catalogue.Labels `json:"product_name,omitempty"`
	Number         *string           `json:"batch_number,omitempty"`
	Expiry         *string           `json:"expiry_date,omitempty"`
	Quantity       *string           `json:"received_quantity,omitempty"`
	Unit           *string           `json:"unit_of_measure,omitempty"`
	Cost           *string           `json:"unit_purchase_cost,omitempty"`
	LocationID     *string           `json:"storage_location_id,omitempty"`
	LocationName   *string           `json:"storage_location_name,omitempty"`
	LocationLabels *catalogue.Labels `json:"storage_location_labels,omitempty"`
	Condition      *string           `json:"stock_condition,omitempty"`
}

const receiptSupplierLabel = `coalesce(CASE WHEN $1 THEN s.company_name END, CASE WHEN $2 THEN s.supplier_name END)`

const receiptOpeningJoin = `LEFT JOIN LATERAL (
	SELECT m.reason FROM stock_batches b JOIN stock_movements m ON m.batch_id = b.batch_id
	WHERE b.stock_receipt_id = r.stock_receipt_id AND m.movement_type = 'opening'
	ORDER BY b.batch_id LIMIT 1
) opening ON true`

func (h *ReceiptHeader) visible(v settings.Visibility) {
	mask(v, "supplier", &h.SupplierID)
	mask(v, "supplier", &h.Supplier)
	mask(v, "supplier_invoice_number", &h.Invoice)
	mask(v, "supplier_billing_date", &h.BillingDate)
	mask(v, "received_at", &h.ReceivedAt)
}

func (s Service) Receipts(ctx context.Context, query, cursor string, limit int) (ReceiptPage, error) {
	out := ReceiptPage{Items: []ReceiptSummary{}}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	v, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `WITH page AS (
		SELECT r.*, `+receiptSupplierLabel+` AS supplier_name
		FROM stock_receipts r LEFT JOIN suppliers s ON s.supplier_id = r.supplier_id
		WHERE (nullif($3, '') IS NULL OR (r.received_at, r.stock_receipt_id) < (
			SELECT received_at, stock_receipt_id FROM stock_receipts WHERE stock_receipt_id = nullif($3, '')::uuid
		)) AND ($4 = '' OR strpos(r.stock_receipt_id::text, lower($4)) > 0
			OR ($5 AND strpos(lower(r.supplier_invoice_number), lower($4)) > 0)
			OR strpos(catalogue_normalized_label(`+receiptSupplierLabel+`), catalogue_normalized_label($4)) > 0)
		ORDER BY r.received_at DESC, r.stock_receipt_id DESC LIMIT $6
	)
	SELECT r.stock_receipt_id, r.supplier_id, r.supplier_name, r.supplier_invoice_number,
		to_char(r.supplier_billing_date, 'YYYY-MM-DD'), r.received_at,
		CASE WHEN opening.reason IS NULL THEN 'purchase' ELSE 'opening' END, opening.reason,
		(SELECT count(*) FROM stock_batches b WHERE b.stock_receipt_id = r.stock_receipt_id)
	FROM page r `+receiptOpeningJoin+`
	ORDER BY r.received_at DESC, r.stock_receipt_id DESC`,
		v.Enabled("supplier") && v.Enabled("company_name"), v.Enabled("supplier") && v.Enabled("supplier_name"),
		cursor, strings.TrimSpace(query), v.Enabled("supplier_invoice_number"), limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(out.Items) == limit {
			out.Next = &out.Items[limit-1].ID
			break
		}
		var item ReceiptSummary
		if err := rows.Scan(&item.ID, &item.SupplierID, &item.Supplier, &item.Invoice, &item.BillingDate,
			&item.ReceivedAt, &item.Kind, &item.Verification, &item.BatchCount); err != nil {
			return out, err
		}
		item.visible(v)
		out.Items = append(out.Items, item)
	}
	if err := rows.Close(); err != nil {
		return out, err
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s Service) Receipt(ctx context.Context, id string) (ReceiptDetail, error) {
	out := ReceiptDetail{ReceiptHeader: ReceiptHeader{ID: id}, Rows: []ReceiptBatch{}}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	v, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		return out, err
	}
	err = tx.QueryRowContext(ctx, `SELECT r.supplier_id, `+receiptSupplierLabel+`,
		r.supplier_invoice_number, to_char(r.supplier_billing_date, 'YYYY-MM-DD'), r.received_at,
		CASE WHEN opening.reason IS NULL THEN 'purchase' ELSE 'opening' END, opening.reason
		FROM stock_receipts r LEFT JOIN suppliers s ON s.supplier_id = r.supplier_id
		`+receiptOpeningJoin+`
		WHERE r.stock_receipt_id = $3`, v.Enabled("company_name"), v.Enabled("supplier_name"), id).
		Scan(&out.SupplierID, &out.Supplier, &out.Invoice, &out.BillingDate, &out.ReceivedAt, &out.Kind, &out.Verification)
	if errors.Is(err, sql.ErrNoRows) {
		return out, database.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	out.visible(v)
	rows, err := tx.QueryContext(ctx, `SELECT b.batch_id, b.product_id, p.product_name_english,
		p.product_name_sinhala, p.product_name_tamil, p.unit_of_measure, b.batch_number,
		to_char(b.expiry_date, 'YYYY-MM-DD'), b.received_quantity::text, b.unit_purchase_cost::text,
		m.storage_location_id, l.storage_location_name, l.storage_location_name_sinhala,
		l.storage_location_name_tamil, m.stock_condition
		FROM stock_batches b JOIN products p ON p.product_id = b.product_id
		JOIN stock_movements m ON m.batch_id = b.batch_id AND m.movement_type IN ('opening', 'receipt')
		JOIN stock_locations l ON l.storage_location_id = m.storage_location_id
		WHERE b.stock_receipt_id = $1 ORDER BY b.batch_id`, id)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var row ReceiptBatch
		var locations catalogue.Labels
		row.Product = &catalogue.Labels{}
		if err := rows.Scan(&row.ID, &row.ProductID, &row.Product.English, &row.Product.Sinhala, &row.Product.Tamil, &row.Unit,
			&row.Number, &row.Expiry, &row.Quantity, &row.Cost, &row.LocationID,
			&locations.English, &locations.Sinhala, &locations.Tamil, &row.Condition); err != nil {
			return out, err
		}
		mask(v, "product_name", &row.ProductID)
		mask(v, "product_name", &row.Product)
		mask(v, "unit_of_measure", &row.Unit)
		mask(v, "batch_number", &row.Number)
		mask(v, "expiry_date", &row.Expiry)
		mask(v, "received_quantity", &row.Quantity)
		mask(v, "unit_purchase_cost", &row.Cost)
		mask(v, "storage_location", &row.LocationID)
		mask(v, "stock_condition", &row.Condition)
		locations = locationLabels(v, locations)
		row.LocationName = firstLocationName(locations)
		if row.LocationName != nil {
			row.LocationLabels = &locations
		}
		out.Rows = append(out.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func mask[T any](visibility settings.Visibility, key string, field **T) {
	if !visibility.Enabled(key) {
		*field = nil
	}
}
