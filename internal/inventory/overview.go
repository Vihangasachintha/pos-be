package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"time"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/settings"
)

const DefaultWarningDays = 30

type OverviewQuery struct {
	Search, Product, Batch, Category, Brand, Supplier, Location, Status, ExpiryStatus string
	ReceivedFrom, ReceivedTo, ExpiryFrom, ExpiryTo, UpdatedFrom, UpdatedTo, Cursor    string
	Limit, WarningDays                                                                int
	Actor                                                                             string
	UseWarningPreference                                                              bool
}

type OverviewSummary struct {
	Products      *int64  `json:"total_products,omitempty"`
	InStock       *int64  `json:"in_stock_products,omitempty"`
	Low           *int64  `json:"low_stock_products,omitempty"`
	Out           *int64  `json:"out_of_stock_products,omitempty"`
	Inactive      *int64  `json:"inactive_products,omitempty"`
	Near          *int64  `json:"near_expiry_batches,omitempty"`
	Expired       *int64  `json:"expired_batches,omitempty"`
	CarryingValue *string `json:"total_inventory_value,omitempty"`
	RetailValue   *string `json:"total_retail_value,omitempty"`
	DamagedValue  *string `json:"damaged_stock_value,omitempty"`
}

type OverviewItem struct {
	ID           string            `json:"id"`
	Name         *catalogue.Labels `json:"product_name,omitempty"`
	SKU          *string           `json:"sku,omitempty"`
	Barcode      *string           `json:"barcode,omitempty"`
	Category     *catalogue.Labels `json:"category,omitempty"`
	Brand        *catalogue.Labels `json:"brand,omitempty"`
	Image        *string           `json:"product_image,omitempty"`
	Unit         *string           `json:"unit_of_measure,omitempty"`
	ProductState *string           `json:"product_status,omitempty"`
	Status       *string           `json:"stock_status,omitempty"`
	List         *string           `json:"unit_selling_price,omitempty"`
	Billing      *string           `json:"unit_billing_price,omitempty"`
	Minimum      *string           `json:"minimum_stock_quantity,omitempty"`
	Physical     *string           `json:"total_quantity,omitempty"`
	Available    *string           `json:"available_stock,omitempty"`
	Held         *string           `json:"held_quantity,omitempty"`
	Damaged      *string           `json:"damaged_quantity,omitempty"`
	Expired      *string           `json:"expired_quantity,omitempty"`
	Average      *string           `json:"average_unit_cost,omitempty"`
	Value        *string           `json:"carrying_value,omitempty"`
	Nearest      *string           `json:"nearest_expiry_date,omitempty"`
	Updated      *time.Time        `json:"last_updated,omitempty"`
}

type OverviewPage struct {
	WarningDays *int            `json:"warning_days,omitempty"`
	Items       []OverviewItem  `json:"items"`
	Summary     OverviewSummary `json:"summary"`
	Next        *string         `json:"next_cursor"`
	BusinessDay string          `json:"business_day"`
}

type OverviewBatch struct {
	ID         string           `json:"id"`
	ReceiptID  string           `json:"receipt_id"`
	Number     *string          `json:"batch_number,omitempty"`
	Supplier   *string          `json:"supplier_name,omitempty"`
	ReceivedAt *time.Time       `json:"received_at,omitempty"`
	Received   *string          `json:"received_quantity,omitempty"`
	Remaining  *string          `json:"remaining_quantity,omitempty"`
	Cost       *string          `json:"unit_purchase_cost,omitempty"`
	Expiry     *string          `json:"expiry_date,omitempty"`
	State      *string          `json:"expiry_status,omitempty"`
	Days       *int             `json:"days_until_expiry,omitempty"`
	Buckets    []OverviewBucket `json:"buckets"`
}

type OverviewBucket struct {
	Location  *string           `json:"storage_location_id,omitempty"`
	Labels    *catalogue.Labels `json:"storage_location,omitempty"`
	Condition *string           `json:"stock_condition,omitempty"`
	Quantity  *string           `json:"on_hand_quantity,omitempty"`
}

type OverviewDetails struct {
	Product OverviewItem    `json:"product"`
	Batches []OverviewBatch `json:"batches"`
	Next    *string         `json:"next_cursor"`
}

const overviewSource = `WITH vars AS (
	SELECT (transaction_timestamp() AT TIME ZONE 'Asia/Colombo')::date AS today, $1::int AS warning,
		$2::text AS search, $3::boolean AS sku, $4::boolean AS barcode, $5::boolean AS names, $6::boolean AS batch_names
), matching_products AS (
	SELECT p.*, (v.search = '' OR (v.sku AND strpos(lower(p.sku),lower(v.search)) > 0)
		OR (v.barcode AND strpos(lower(p.barcode),lower(v.search)) > 0)
		OR (v.names AND (strpos(lower(p.product_name_english),lower(v.search)) > 0
			OR strpos(lower(p.product_name_sinhala),lower(v.search)) > 0
			OR strpos(lower(p.product_name_tamil),lower(v.search)) > 0))) AS text_match
	FROM products p CROSS JOIN vars v
	WHERE (nullif($7,'') IS NULL OR p.product_id = nullif($7,'')::uuid)
		AND (nullif($8,'') IS NULL OR p.category_id = nullif($8,'')::uuid)
		AND (nullif($9,'') IS NULL OR p.brand_id = nullif($9,'')::uuid)
), scoped AS (
	SELECT b.*, l.stock_receipt_id,l.batch_number,l.expiry_date,l.received_quantity,l.unit_purchase_cost,
		r.received_at,r.supplier_id, l.expiry_date - v.today AS days_until,
		CASE WHEN l.expiry_date IS NULL THEN 'undated' WHEN l.expiry_date <= v.today THEN 'expired'
			WHEN l.expiry_date <= v.today + v.warning THEN 'near' ELSE 'future' END AS expiry_status,
		stock_is_available(p.product_status,b.stock_condition,b.on_hand_quantity,l.expiry_date,v.today) AS eligible
	FROM matching_products p JOIN stock_balances b USING (product_id) JOIN stock_batches l USING (batch_id,product_id)
	JOIN stock_receipts r USING (stock_receipt_id) CROSS JOIN vars v
	WHERE (coalesce(p.text_match,false) OR (v.batch_names AND strpos(lower(l.batch_number),lower(v.search)) > 0))
		AND (nullif($10,'') IS NULL OR r.supplier_id = nullif($10,'')::uuid)
		AND (nullif($11,'') IS NULL OR b.storage_location_id = nullif($11,'')::uuid)
		AND (nullif($12,'') IS NULL OR b.batch_id = nullif($12,'')::uuid)
		AND (nullif($13,'') IS NULL OR r.received_at >= nullif($13,'')::date::timestamp AT TIME ZONE 'Asia/Colombo')
		AND (nullif($14,'') IS NULL OR r.received_at < (nullif($14,'')::date + 1)::timestamp AT TIME ZONE 'Asia/Colombo')
		AND (nullif($15,'') IS NULL OR l.expiry_date >= nullif($15,'')::date)
		AND (nullif($16,'') IS NULL OR l.expiry_date <= nullif($16,'')::date)
		AND ($17 <> 'near' OR b.on_hand_quantity > 0)
		AND ($17 = '' OR CASE WHEN l.expiry_date IS NULL THEN 'undated' WHEN l.expiry_date <= v.today THEN 'expired'
			WHEN l.expiry_date <= v.today + v.warning THEN 'near' ELSE 'future' END = $17)
), stock AS (
	SELECT product_id, sum(on_hand_quantity) AS physical,
		coalesce(sum(on_hand_quantity) FILTER (WHERE eligible),0) AS available,
		coalesce(sum(on_hand_quantity) FILTER (WHERE stock_condition = 'held'),0) AS held,
		coalesce(sum(on_hand_quantity) FILTER (WHERE stock_condition = 'damaged'),0) AS damaged,
		coalesce(sum(on_hand_quantity) FILTER (WHERE expiry_status = 'expired'),0) AS expired,
		sum(on_hand_quantity * unit_purchase_cost) AS value,
		coalesce(sum(on_hand_quantity * unit_purchase_cost) FILTER (WHERE stock_condition = 'damaged'),0) AS damaged_value,
		min(expiry_date) FILTER (WHERE eligible) AS nearest,
		count(DISTINCT batch_id) FILTER (WHERE on_hand_quantity > 0 AND expiry_status = 'near') AS near_batches,
		count(DISTINCT batch_id) FILTER (WHERE on_hand_quantity > 0 AND expiry_status = 'expired') AS expired_batches,
		max(updated_at) AS stock_update
	FROM scoped GROUP BY product_id
), overview AS (
	SELECT p.*, coalesce(s.physical,0) AS physical, coalesce(s.available,0) AS available,
		coalesce(s.held,0) AS held, coalesce(s.damaged,0) AS damaged, coalesce(s.expired,0) AS expired,
		coalesce(s.value,0) AS value, coalesce(s.damaged_value,0) AS damaged_value,
		round(s.value / nullif(s.physical,0),6) AS average, s.nearest, s.near_batches,s.expired_batches,
		greatest(p.updated_at,s.stock_update) AS stock_update,
		CASE WHEN p.product_status = 'inactive' THEN 'inactive' WHEN coalesce(s.available,0) = 0 THEN 'out'
			WHEN s.available <= p.minimum_stock_quantity THEN 'low' ELSE 'in_stock' END AS stock_status
	FROM matching_products p LEFT JOIN stock s USING (product_id)
	WHERE s.product_id IS NOT NULL OR (p.text_match AND NOT $18::boolean)
), filtered AS (
	SELECT * FROM overview WHERE ($19 = '' OR stock_status = $19)
		AND (nullif($20,'') IS NULL OR stock_update >= nullif($20,'')::date::timestamp AT TIME ZONE 'Asia/Colombo')
		AND (nullif($21,'') IS NULL OR stock_update < (nullif($21,'')::date + 1)::timestamp AT TIME ZONE 'Asia/Colombo')
)`

const overviewProductFields = `jsonb_build_object(
	'id',p.product_id,'sku',p.sku,'barcode',p.barcode,'product_name',
	jsonb_build_object('en',p.product_name_english,'si',p.product_name_sinhala,'ta',p.product_name_tamil),
	'category',CASE WHEN c.category_id IS NOT NULL THEN jsonb_build_object('en',c.category_name_english,
		'si',c.category_name_sinhala,'ta',c.category_name_tamil) END,
	'brand',CASE WHEN b.brand_id IS NOT NULL THEN jsonb_build_object('en',b.brand_name,
		'si',b.brand_name_sinhala,'ta',b.brand_name_tamil) END,
	'product_image',p.image_url,'unit_of_measure',p.unit_of_measure,'product_status',p.product_status,
	'stock_status',p.stock_status,'unit_selling_price',p.unit_selling_price::text,
	'minimum_stock_quantity',p.minimum_stock_quantity::text,'total_quantity',p.physical::text,
	'available_stock',p.available::text,'held_quantity',p.held::text,'damaged_quantity',p.damaged::text,
	'expired_quantity',p.expired::text,'average_unit_cost',p.average::text,'carrying_value',round(p.value,2)::text,
	'nearest_expiry_date',p.nearest,'last_updated',p.stock_update)`

const overviewJoins = `LEFT JOIN categories c ON c.category_id = p.category_id LEFT JOIN brands b ON b.brand_id = p.brand_id`

func (q OverviewQuery) args(v settings.Visibility, reporting bool) []any {
	hidden := func(key, value string) string {
		if v.Enabled(key) {
			return value
		}
		return ""
	}
	q.Category, q.Brand, q.Supplier = hidden("category", q.Category), hidden("brand", q.Brand), hidden("supplier", q.Supplier)
	q.Brand = hidden("brand_name", q.Brand)
	if !v.Enabled("category_name_english") && !v.Enabled("category_name_sinhala") && !v.Enabled("category_name_tamil") {
		q.Category = ""
	}
	q.Location = hidden("storage_location", q.Location)
	if !reporting {
		q.Status = hidden("stock_status", q.Status)
		q.ExpiryStatus = hidden("expiry_status", q.ExpiryStatus)
	}
	q.ReceivedFrom, q.ReceivedTo = hidden("received_at", q.ReceivedFrom), hidden("received_at", q.ReceivedTo)
	q.ExpiryFrom, q.ExpiryTo = hidden("expiry_date", q.ExpiryFrom), hidden("expiry_date", q.ExpiryTo)
	q.UpdatedFrom, q.UpdatedTo = hidden("last_updated", q.UpdatedFrom), hidden("last_updated", q.UpdatedTo)
	return []any{q.WarningDays, q.Search, v.Enabled("sku"), v.Enabled("barcode"), v.Enabled("product_name"),
		v.Enabled("batch_number"), q.Product, q.Category, q.Brand, q.Supplier, q.Location, q.Batch,
		q.ReceivedFrom, q.ReceivedTo, q.ExpiryFrom, q.ExpiryTo, q.ExpiryStatus,
		q.Supplier != "" || q.Location != "" || q.Batch != "" || q.ReceivedFrom != "" || q.ReceivedTo != "" ||
			q.ExpiryFrom != "" || q.ExpiryTo != "" || q.ExpiryStatus != "",
		q.Status, q.UpdatedFrom, q.UpdatedTo}
}

func (p *OverviewItem) visible(v settings.Visibility, offer string) error {
	price, err := catalogue.BillingPrice(*p.List, offer)
	if err != nil {
		return err
	}
	p.Billing = &price
	for key, field := range map[string]**string{
		"sku": &p.SKU, "barcode": &p.Barcode, "product_image": &p.Image, "unit_of_measure": &p.Unit,
		"product_status": &p.ProductState, "stock_status": &p.Status, "unit_selling_price": &p.List,
		"unit_billing_price": &p.Billing, "minimum_stock_quantity": &p.Minimum, "total_quantity": &p.Physical,
		"available_stock": &p.Available, "average_unit_cost": &p.Average, "total_inventory_value": &p.Value,
		"nearest_expiry_date": &p.Nearest,
	} {
		mask(v, key, field)
	}
	mask(v, "stock_condition", &p.Held)
	mask(v, "stock_condition", &p.Damaged)
	mask(v, "expiry_status", &p.Expired)
	mask(v, "product_name", &p.Name)
	mask(v, "category", &p.Category)
	mask(v, "brand", &p.Brand)
	mask(v, "brand_name", &p.Brand)
	if p.Category != nil {
		mask(v, "category_name_english", &p.Category.English)
		mask(v, "category_name_sinhala", &p.Category.Sinhala)
		mask(v, "category_name_tamil", &p.Category.Tamil)
	}
	mask(v, "last_updated", &p.Updated)
	if p.Image != nil {
		p.Image = new("/api/v1/products/" + p.ID + "/image?v=" + *p.Image)
	}
	return nil
}

func (s Service) Overview(ctx context.Context, q OverviewQuery) (OverviewPage, error) {
	out := OverviewPage{Items: []OverviewItem{}}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	v, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		return out, err
	}
	if q.UseWarningPreference {
		q.WarningDays, err = ExpiryWarningDays(ctx, tx, q.Actor)
		if err != nil {
			return out, err
		}
	}
	if v.Enabled("near_expiry_batches") {
		out.WarningDays = &q.WarningDays
	}
	args := q.args(v, false)
	var pricesJSON []byte
	err = tx.QueryRowContext(ctx, overviewSource+`
		SELECT (SELECT today::text FROM vars), count(*), count(*) FILTER (WHERE stock_status = 'in_stock'),
		count(*) FILTER (WHERE stock_status = 'low'), count(*) FILTER (WHERE stock_status = 'out'),
		count(*) FILTER (WHERE stock_status = 'inactive'), coalesce(sum(near_batches),0),
		coalesce(sum(expired_batches),0), round(coalesce(sum(value),0),2)::text,
		round(coalesce(sum(damaged_value),0),2)::text,
		coalesce(jsonb_agg(jsonb_build_array(available::text,unit_selling_price::text,offer_rate::text))
			FILTER (WHERE available > 0 AND $22), '[]'::jsonb)
		FROM filtered`, append(args, v.Enabled("total_retail_value"))...).
		Scan(&out.BusinessDay, &out.Summary.Products, &out.Summary.InStock, &out.Summary.Low, &out.Summary.Out,
			&out.Summary.Inactive, &out.Summary.Near, &out.Summary.Expired, &out.Summary.CarryingValue,
			&out.Summary.DamagedValue, &pricesJSON)
	if err != nil {
		return out, err
	}
	if v.Enabled("total_retail_value") {
		var prices [][3]string
		if err := json.Unmarshal(pricesJSON, &prices); err != nil {
			return out, err
		}
		value, err := retailValue(prices)
		if err != nil {
			return out, err
		}
		out.Summary.RetailValue = &value
	}
	for key, field := range map[string]**int64{
		"total_products": &out.Summary.Products, "in_stock_products": &out.Summary.InStock,
		"low_stock_products": &out.Summary.Low, "out_of_stock_products": &out.Summary.Out,
		"product_status": &out.Summary.Inactive, "near_expiry_batches": &out.Summary.Near,
		"expired_batches": &out.Summary.Expired,
	} {
		mask(v, key, field)
	}
	mask(v, "total_inventory_value", &out.Summary.CarryingValue)
	mask(v, "damaged_stock_value", &out.Summary.DamagedValue)
	rows, err := tx.QueryContext(ctx, overviewSource+`
		SELECT `+overviewProductFields+`, p.offer_rate::text FROM filtered p `+overviewJoins+`
		WHERE (nullif($22,'') IS NULL OR (CASE WHEN $24 THEN p.stock_update ELSE '-infinity'::timestamptz END,p.product_id) < (
			SELECT CASE WHEN $24 THEN stock_update ELSE '-infinity'::timestamptz END, product_id
			FROM filtered WHERE product_id = nullif($22,'')::uuid))
		ORDER BY CASE WHEN $24 THEN p.stock_update END DESC,p.product_id DESC LIMIT $23`,
		append(args, q.Cursor, q.Limit+1, v.Enabled("last_updated"))...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(out.Items) == q.Limit {
			out.Next = &out.Items[q.Limit-1].ID
			break
		}
		var item OverviewItem
		var raw []byte
		var offer string
		if err := rows.Scan(&raw, &offer); err != nil {
			return out, err
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return out, err
		}
		if err := item.visible(v, offer); err != nil {
			return out, err
		}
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

func retailValue(prices [][3]string) (string, error) {
	value := new(big.Rat)
	for _, entry := range prices {
		units, _ := new(big.Rat).SetString(entry[0])
		price, err := catalogue.BillingPrice(entry[1], entry[2])
		if err != nil {
			return "", err
		}
		rate, _ := new(big.Rat).SetString(price)
		value.Add(value, units.Mul(units, rate))
	}
	return value.FloatString(2), nil
}

func (s Service) OverviewDetails(ctx context.Context, q OverviewQuery) (OverviewDetails, error) {
	out := OverviewDetails{Batches: []OverviewBatch{}}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	v, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		return out, err
	}
	if q.UseWarningPreference {
		q.WarningDays, err = ExpiryWarningDays(ctx, tx, q.Actor)
		if err != nil {
			return out, err
		}
	}
	args := q.args(v, false)
	var raw []byte
	var offer string
	err = tx.QueryRowContext(ctx, overviewSource+` SELECT `+overviewProductFields+`,
		p.offer_rate::text FROM filtered p `+overviewJoins, args...).Scan(&raw, &offer)
	if errors.Is(err, sql.ErrNoRows) {
		return out, database.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(raw, &out.Product); err != nil {
		return out, err
	}
	if err := out.Product.visible(v, offer); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, overviewSource+`, page AS (
		SELECT batch_id, stock_receipt_id, batch_number, received_at, received_quantity, unit_purchase_cost,
			expiry_date, expiry_status, days_until,scoped.supplier_id,sum(on_hand_quantity) AS remaining
		FROM scoped JOIN filtered USING (product_id)
		WHERE (nullif($22,'') IS NULL OR batch_id > nullif($22,'')::uuid)
		GROUP BY batch_id,stock_receipt_id,batch_number,received_at,received_quantity,unit_purchase_cost,
			expiry_date,expiry_status,days_until,scoped.supplier_id
		ORDER BY batch_id LIMIT $23
	), buckets AS (
		SELECT s.batch_id,CASE WHEN $24 THEN storage_location_id END AS location_id,
			CASE WHEN $25 THEN stock_condition END AS condition,sum(on_hand_quantity) AS quantity
		FROM scoped s JOIN page USING (batch_id) GROUP BY s.batch_id,2,3
	), details AS (
		SELECT k.batch_id,jsonb_agg(jsonb_strip_nulls(jsonb_build_object('storage_location_id',k.location_id,
			'storage_location',CASE WHEN k.location_id IS NOT NULL THEN jsonb_build_object('en',l.storage_location_name,
				'si',l.storage_location_name_sinhala,'ta',l.storage_location_name_tamil) END,
			'stock_condition',k.condition,'on_hand_quantity',CASE WHEN $28 THEN k.quantity::text END))
			ORDER BY k.location_id,k.condition) AS buckets
		FROM buckets k LEFT JOIN stock_locations l ON l.storage_location_id = k.location_id GROUP BY k.batch_id
	)
	SELECT p.batch_id,p.stock_receipt_id,p.batch_number,
		coalesce(CASE WHEN $26 THEN s.company_name END,CASE WHEN $27 THEN s.supplier_name END),
		p.received_at,p.received_quantity::text,p.remaining::text,p.unit_purchase_cost::text,p.expiry_date::text,
		p.expiry_status,p.days_until,d.buckets
	FROM page p JOIN details d USING (batch_id) LEFT JOIN suppliers s ON s.supplier_id = p.supplier_id
	ORDER BY p.batch_id`, append(args, q.Cursor, q.Limit+1, v.Enabled("storage_location"), v.Enabled("stock_condition"),
		v.Enabled("supplier") && v.Enabled("company_name"), v.Enabled("supplier") && v.Enabled("supplier_name"),
		v.Enabled("on_hand_quantity"))...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(out.Batches) == q.Limit {
			out.Next = &out.Batches[q.Limit-1].ID
			break
		}
		var b OverviewBatch
		if err := rows.Scan(&b.ID, &b.ReceiptID, &b.Number, &b.Supplier, &b.ReceivedAt, &b.Received,
			&b.Remaining, &b.Cost, &b.Expiry, &b.State, &b.Days, &raw); err != nil {
			return out, err
		}
		if err := json.Unmarshal(raw, &b.Buckets); err != nil {
			return out, err
		}
		for key, field := range map[string]**string{
			"batch_number": &b.Number, "received_quantity": &b.Received, "remaining_quantity": &b.Remaining,
			"unit_purchase_cost": &b.Cost, "expiry_date": &b.Expiry, "expiry_status": &b.State,
		} {
			mask(v, key, field)
		}
		mask(v, "received_at", &b.ReceivedAt)
		mask(v, "days_until_expiry", &b.Days)
		out.Batches = append(out.Batches, b)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func ParseStockDate(value string) bool { return value != "" && validReceiptDate(value) }

func CleanStockSearch(value string) string { return strings.TrimSpace(value) }
