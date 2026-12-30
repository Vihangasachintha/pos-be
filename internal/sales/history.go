package sales

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/settings"
)

type HistoryQuery struct {
	Search, From, To, TimeFrom, TimeTo, Method, Status, Discount, Min, Max, Cursor string
	Limit                                                                          int
	PostedOnly                                                                     bool
}

type saleFields map[string]json.RawMessage

type HistoryPage struct {
	Items   []saleFields `json:"items"`
	Summary saleFields   `json:"summary"`
	Next    *string      `json:"next_cursor"`
}

type SaleDetail struct {
	ReadOnly bool         `json:"read_only,omitempty"`
	Invoice  saleFields   `json:"invoice"`
	Customer *saleFields  `json:"customer"`
	Items    []saleFields `json:"items"`
	Payments []saleFields `json:"payments"`
	Refunds  []saleFields `json:"refunds"`
}

// Mask only registered workbook fields. Technical identifiers and workflow
// state used to connect authorized actions have separate names.
func (f saleFields) visible(v settings.Visibility) saleFields {
	for key := range f {
		if _, controlled := v[key]; controlled && !v.Enabled(key) {
			delete(f, key)
		}
	}
	return f
}

func fieldJSON(reader interface{ Scan(...any) error }, out any) error {
	var raw []byte
	if err := reader.Scan(&raw); err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

const historySelection = `
	SELECT s.*, c.customer_name
	FROM sales s LEFT JOIN customers c USING (customer_id)
	WHERE ($1 = '' OR ($12 AND lower(s.invoice_number) = lower($1))
	 OR ($13 AND strpos(catalogue_normalized_label(c.customer_name),catalogue_normalized_label($1)) > 0)
	 OR ($14 AND strpos(c.mobile_number,$1) > 0)
	 OR EXISTS (SELECT FROM sale_items i WHERE i.transaction_id = s.transaction_id
		AND (($15 AND strpos(catalogue_normalized_label(i.product_name),catalogue_normalized_label($1)) > 0)
		  OR ($16 AND i.barcode = $1)))
	 OR ($17 AND EXISTS (SELECT FROM sale_payments p WHERE p.transaction_id = s.transaction_id AND p.payment_reference = $1)))
	AND (NOT $18 OR s.sale_status = 'posted')
	AND ($6 = '' OR EXISTS (SELECT FROM sale_payments p WHERE p.transaction_id = s.transaction_id AND p.payment_method = $6))
	AND ($7 = '' OR s.payment_status = $7)
	AND ($8 = '' OR (s.total_discount > 0) = ($8 = 'yes'))
	AND (nullif($9,'') IS NULL OR s.grand_total >= nullif($9,'')::numeric)
	AND (nullif($10,'') IS NULL OR s.grand_total <= nullif($10,'')::numeric)`

// Intervals are [local date start, day after local date end), with an optional
// time-of-day window on each selected date. The same snapshot serves both reads.
func historyPeriod(column string) string {
	local := "(" + column + " AT TIME ZONE 'Asia/Colombo')"
	return ` (nullif($2,'') IS NULL OR ` + column + ` >= (nullif($2,'')::date::timestamp AT TIME ZONE 'Asia/Colombo'))
	AND (nullif($3,'') IS NULL OR ` + column + ` < ((nullif($3,'')::date + 1)::timestamp AT TIME ZONE 'Asia/Colombo'))
	AND (nullif($4,'') IS NULL OR ` + local + `::time >= nullif($4,'')::time)
	AND (nullif($5,'') IS NULL OR ` + local + `::time < nullif($5,'')::time)
	AND ` + column + ` <= transaction_timestamp()`
}

const saleLineFacts = `
	(SELECT count(DISTINCT i.product_id) FROM sale_items i WHERE i.transaction_id = s.transaction_id) AS item_count,
	(SELECT CASE WHEN count(DISTINCT p.payment_method) > 1 THEN 'split' ELSE min(p.payment_method) END
	 FROM sale_payments p WHERE p.transaction_id = s.transaction_id AND p.payment_status = 'confirmed') AS payment_method,
	CASE WHEN f.unsettled THEN 'pending' WHEN f.credit_amount = s.grand_total AND f.credit_amount > 0 THEN 'full'
		WHEN f.credit_amount > 0 THEN 'partial' WHEN f.attempts > 0 THEN 'failed' ELSE 'none' END AS refund_status`

const saleRefundFacts = `CROSS JOIN LATERAL (
	SELECT count(*) AS attempts, coalesce(sum(r.refund_amount) FILTER (WHERE r.refund_status = 'confirmed'),0.00)::text AS total,
		coalesce(sum(r.refund_amount) FILTER (WHERE r.refund_status = 'confirmed'),0.00) AS credit_amount,
		coalesce(sum(r.refund_amount) FILTER (WHERE r.unresolved),0.00)::text AS pending,
		coalesce(bool_or(r.unresolved),false) AS unsettled
	FROM (
		SELECT a.*,(a.refund_status = 'pending' OR (a.refund_status = 'failed'
			AND EXISTS (SELECT FROM refunds b WHERE b.refund_group_id = a.refund_group_id AND b.refund_status <> 'failed')
			AND a.refund_id = (SELECT b.refund_id FROM refunds b WHERE b.refund_group_id = a.refund_group_id
				AND b.payment_id = a.payment_id ORDER BY (b.refund_status = 'failed'),b.refund_id LIMIT 1))) AS unresolved
		FROM refunds a WHERE a.transaction_id = s.transaction_id
	) r
) f`

func (s Service) History(ctx context.Context, q HistoryQuery) (HistoryPage, error) {
	out := HistoryPage{Items: []saleFields{}}
	tx, err := database.BeginReport(ctx, s.db)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	v, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		return out, err
	}
	out, err = HistorySnapshot(ctx, tx, v, q, "")
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

// HistorySnapshot reads history and reporting totals in the supplied transaction snapshot.
// businessDay is an internal reporting scope, independent of presentation settings.
func HistorySnapshot(ctx context.Context, tx *sql.Tx, v settings.Visibility, q HistoryQuery, businessDay string) (HistoryPage, error) {
	out := HistoryPage{Items: []saleFields{}}
	if businessDay != "" {
		q.From, q.To, q.PostedOnly = businessDay, businessDay, true
	} else {
		if !v.Enabled("transaction_date") {
			q.From, q.To = "", ""
		}
		if !v.Enabled("sale_status") {
			q.PostedOnly = false
		}
	}
	if !v.Enabled("transaction_time") {
		q.TimeFrom, q.TimeTo = "", ""
	}
	if !v.Enabled("payment_method") {
		q.Method = ""
	}
	if !v.Enabled("payment_status") {
		q.Status = ""
	}
	if !v.Enabled("discount_applied") {
		q.Discount = ""
	}
	if !v.Enabled("grand_total") {
		q.Min, q.Max = "", ""
	}
	// Keep placeholder numbering identical in both queries. The cursor belongs
	// only to the page. Whole-set summary values do not depend on it.
	args := []any{q.Search, q.From, q.To, q.TimeFrom, q.TimeTo, q.Method, q.Status, q.Discount, q.Min, q.Max,
		q.Cursor, v.Enabled("invoice_number"), v.Enabled("customer_name"), v.Enabled("customer_mobile_number"),
		v.Enabled("product_name"), v.Enabled("barcode"), v.Enabled("payment_reference"), q.PostedOnly}
	err := fieldJSON(tx.QueryRowContext(ctx, `WITH selected AS (`+historySelection+`), matching_page AS MATERIALIZED (
		SELECT s.* FROM selected s WHERE `+historyPeriod("s.transaction_date_and_time")+`
		AND (nullif($11,'') IS NULL OR (s.transaction_date_and_time,s.transaction_id) <
			(SELECT transaction_date_and_time,transaction_id FROM sales WHERE transaction_id = nullif($11,'')::uuid))
		ORDER BY s.transaction_date_and_time DESC,s.transaction_id DESC LIMIT $19
	), page AS (
		SELECT s.transaction_id AS id,s.invoice_number,s.transaction_date_and_time AS transaction_date,
			s.transaction_date_and_time AS transaction_time,s.customer_name,s.customer_id IS NULL AS walk_in,s.subtotal::text,s.total_discount::text,
			s.grand_total::text,s.payment_status,s.sale_status,f.total AS total_refunded,`+saleLineFacts+`
		FROM matching_page s `+saleRefundFacts+`
	) SELECT coalesce(jsonb_agg(to_jsonb(page) ORDER BY transaction_date DESC,id DESC),'[]') FROM page`, append(args, q.Limit+1)...), &out.Items)
	if err != nil {
		return out, err
	}
	if len(out.Items) > q.Limit {
		var id string
		if err := json.Unmarshal(out.Items[q.Limit-1]["id"], &id); err != nil {
			return out, err
		}
		out.Next = &id
		out.Items = out.Items[:q.Limit]
	}
	for _, item := range out.Items {
		item.visible(v)
	}
	if err := historySummary(ctx, tx, args, &out.Summary); err != nil {
		return out, err
	}
	if businessDay == "" {
		out.Summary.visible(v)
	}
	return out, nil
}

func historySummary(ctx context.Context, tx *sql.Tx, args []any, out *saleFields) error {
	return fieldJSON(tx.QueryRowContext(ctx, `WITH selected AS MATERIALIZED (`+historySelection+`
		AND $11::text IS NOT NULL AND s.sale_status = 'posted'), posted_in_period AS MATERIALIZED (
		SELECT transaction_id,subtotal,total_discount,grand_total
		FROM selected s WHERE `+historyPeriod("s.transaction_date_and_time")+`
	), applied_at_cutoff AS (
		SELECT p.transaction_id,sum(p.payment_amount) AS amount
		FROM posted_in_period s JOIN sale_payments p USING (transaction_id)
		WHERE p.payment_status = 'confirmed' AND p.payment_date_and_time <= transaction_timestamp()
			AND (nullif($3,'') IS NULL OR p.payment_date_and_time <
				((nullif($3,'')::date + 1)::timestamp AT TIME ZONE 'Asia/Colombo'))
		GROUP BY p.transaction_id
	), sold AS (
		SELECT coalesce(sum(s.subtotal),0) AS gross,coalesce(sum(s.total_discount),0) AS discount,
			count(*) AS count,round(avg(s.grand_total),2) AS average,
			coalesce(sum(greatest(0,s.grand_total - coalesce(p.amount,0))),0) AS due
		FROM posted_in_period s LEFT JOIN applied_at_cutoff p USING (transaction_id)
	), issued AS (
		SELECT coalesce(sum(i.quantity*i.unit_cost_at_sale),0) AS cost,
			coalesce(bool_or(i.unit_cost_at_sale IS NULL),false) AS unknown_cost
		FROM posted_in_period s LEFT JOIN sale_items i USING (transaction_id)
	), paid AS (
		SELECT coalesce(sum(p.payment_amount),0) AS value FROM selected s JOIN sale_payments p USING (transaction_id)
		WHERE p.payment_status = 'confirmed' AND `+historyPeriod("p.payment_date_and_time")+`
	), credited AS (
		SELECT coalesce(sum(r.refund_amount),0) AS value,coalesce(sum((
			SELECT sum(i.refunded_tax_amount) FROM refund_items i WHERE i.refund_id = r.refund_id)),0) AS tax
		FROM selected s JOIN refunds r USING (transaction_id)
		WHERE r.refund_status = 'confirmed' AND `+historyPeriod("r.refund_date_and_time")+`
	), returned AS (
		SELECT coalesce(sum(m.quantity_change*m.unit_cost),0) AS cost,
			coalesce(bool_or(m.unit_cost IS NULL),false) AS unknown_cost FROM stock_movements m
		JOIN refunds r ON r.refund_id::text = split_part(m.reference_number,':',2)
		JOIN selected s ON s.transaction_id = r.transaction_id
		WHERE m.movement_type = 'return' AND m.reference_number LIKE 'refund:%:issue:%'
			AND `+historyPeriod("m.movement_date_and_time")+`
	)
	SELECT jsonb_build_object('gross_sales',round(sold.gross,2)::text,'total_discounts',round(sold.discount,2)::text,
		'total_transactions',sold.count,'average_transaction_value',sold.average::text,'outstanding_payments',round(sold.due,2)::text,
		'total_refunds',round(credited.value,2)::text,'total_collected',round(paid.value - credited.value,2)::text,
		'net_sales',round(sold.gross-sold.discount-credited.value+credited.tax,2)::text,
		'gross_profit',CASE WHEN NOT (issued.unknown_cost OR returned.unknown_cost)
			THEN round(sold.gross-sold.discount-credited.value+credited.tax-issued.cost+returned.cost,2)::text END)
	FROM sold,issued,paid,credited,returned`, args...), out)
}

func (s Service) Detail(ctx context.Context, id string) (SaleDetail, error) {
	var out SaleDetail
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	v, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		return out, err
	}
	err = fieldJSON(tx.QueryRowContext(ctx, `SELECT to_jsonb(d) FROM (
		SELECT s.transaction_id AS id,s.transaction_id,s.invoice_number,s.transaction_date_and_time AS transaction_date,
			s.transaction_date_and_time AS transaction_time,s.sale_status,s.sale_status AS workflow_sale_status,
			s.payment_status,s.notes AS sale_notes,s.loyalty_points_earned,s.loyalty_points_redeemed,
			s.subtotal::text,s.item_discount_total::text,s.invoice_discount::text,s.loyalty_discount::text,s.total_discount::text,
			s.taxable_amount::text,s.tax_amount::text,s.additional_charges::text,s.grand_total::text,
			p.amount::text AS amount_paid,(s.grand_total-p.amount)::text AS outstanding_amount,
			(s.grand_total-p.amount-p.pending)::text AS collectible_amount,p.pending::text AS pending_payment_amount,
			f.total AS total_refunded,f.pending AS pending_refund_amount,`+saleLineFacts+`
		FROM sales s `+saleRefundFacts+`
		CROSS JOIN LATERAL (SELECT coalesce(sum(payment_amount) FILTER (WHERE payment_status = 'confirmed'),0.00) AS amount,
			coalesce(sum(payment_amount) FILTER (WHERE payment_status = 'pending'),0.00) AS pending
			FROM sale_payments WHERE transaction_id = s.transaction_id) p WHERE s.transaction_id = $1
	) d`, id), &out.Invoice)
	if errors.Is(err, sql.ErrNoRows) {
		return out, database.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	out.Invoice.visible(v)
	err = fieldJSON(tx.QueryRowContext(ctx, `SELECT to_jsonb(c) FROM (SELECT c.customer_id,c.customer_name,
		c.mobile_number AS customer_mobile_number,c.membership_number FROM sales s JOIN customers c USING (customer_id)
		WHERE s.transaction_id = $1) c`, id), &out.Customer)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if out.Customer != nil {
		out.Customer.visible(v)
	}
	if err := s.detailRecords(ctx, tx, v, id, &out); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s Service) detailRecords(ctx context.Context, tx *sql.Tx, v settings.Visibility, id string, out *SaleDetail) error {
	err := fieldJSON(tx.QueryRowContext(ctx, `SELECT coalesce(jsonb_agg(to_jsonb(d) ORDER BY d.sku,d.id),'[]') FROM (
		SELECT i.sale_item_id AS id,i.sku,i.barcode,i.product_name,b.batch_number,i.quantity::text,i.unit_of_measure,
			i.unit_selling_price::text,i.unit_billing_price::text,i.unit_cost_at_sale::text,i.discount_amount::text,
			i.tax_amount::text,i.line_total::text
		FROM sale_items i JOIN stock_batches b USING (batch_id,product_id) WHERE i.transaction_id = $1) d`, id), &out.Items)
	if err != nil {
		return err
	}
	remaining, err := refundEntitlements(ctx, tx, id)
	if err != nil {
		return err
	}
	byID := make(map[string]lineEntitlement, len(remaining))
	for _, line := range remaining {
		byID[line.ID] = line
	}
	for _, item := range out.Items {
		var key string
		if err := json.Unmarshal(item["id"], &key); err != nil {
			return err
		}
		line := byID[key]
		for name, value := range map[string]string{"returnable_quantity": line.quantity, "refundable_amount": line.remaining, "refundable_tax": line.tax} {
			item[name], _ = json.Marshal(value)
		}
		item.visible(v)
	}
	err = fieldJSON(tx.QueryRowContext(ctx, `SELECT coalesce(jsonb_agg(to_jsonb(d) ORDER BY payment_date_and_time,id),'[]') FROM (
		SELECT p.payment_id AS id,p.payment_date_and_time,p.payment_method,p.payment_reference,p.payment_amount::text,
			p.payment_status,p.payment_status AS workflow_status,(p.payment_method <> 'cash') AS requires_reference,
			(CASE WHEN p.payment_status <> 'confirmed' THEN 0.00 ELSE p.payment_amount -
				coalesce((SELECT sum(r.refund_amount) FROM refunds r WHERE r.payment_id = p.payment_id AND r.refund_status <> 'failed'),0)
			 END)::text AS refundable_amount
		FROM sale_payments p WHERE p.transaction_id = $1) d`, id), &out.Payments)
	if err != nil {
		return err
	}
	for _, item := range out.Payments {
		item.visible(v)
	}
	err = fieldJSON(tx.QueryRowContext(ctx, `SELECT coalesce(jsonb_agg(to_jsonb(d) ORDER BY refund_date_and_time,id),'[]') FROM (
		SELECT r.refund_id AS id,r.refund_group_id,r.payment_id,r.refund_date_and_time,r.refund_method,r.refund_reference,
			r.refund_amount::text,r.refund_status,r.refund_status AS workflow_status,r.refund_reason,
			(r.refund_status = 'failed' AND EXISTS (SELECT FROM refunds a WHERE a.refund_group_id = r.refund_group_id AND a.refund_status <> 'failed')
			 AND NOT EXISTS (SELECT FROM refunds a WHERE a.refund_group_id = r.refund_group_id AND a.payment_id = r.payment_id
				AND a.refund_status <> 'failed')) AS replaceable,
			NOT EXISTS (SELECT FROM refunds a WHERE a.refund_group_id = r.refund_group_id AND NOT EXISTS (
				SELECT FROM refunds c WHERE c.refund_group_id = a.refund_group_id AND c.payment_id = a.payment_id
					AND c.refund_status = 'confirmed')) AS group_settled,
			(SELECT coalesce(jsonb_agg(to_jsonb(i) ORDER BY sale_item_id),'[]') FROM (
				SELECT ri.sale_item_id,ri.returned_quantity::text,ri.restocked_quantity::text,
					ri.refunded_line_amount::text,ri.refunded_tax_amount::text
				FROM refund_items ri WHERE ri.refund_id = r.refund_id) i) AS allocations
		FROM refunds r WHERE r.transaction_id = $1) d`, id), &out.Refunds)
	if err != nil {
		return err
	}
	for _, refund := range out.Refunds {
		var allocations []saleFields
		if err := json.Unmarshal(refund["allocations"], &allocations); err != nil {
			return err
		}
		for _, item := range allocations {
			item.visible(v)
		}
		refund["allocations"], err = json.Marshal(allocations)
		if err != nil {
			return err
		}
		refund.visible(v)
	}
	return nil
}
