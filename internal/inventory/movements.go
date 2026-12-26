package inventory

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/settings"
)

type MovementQuery struct {
	Search, Product, Batch, Location, Type, From, To, Reference, Movement, Cursor string
	Limit                                                                         int
}

type Movement struct {
	ID        string            `json:"id"`
	ProductID *string           `json:"product_id,omitempty"`
	BatchID   string            `json:"batch_id"`
	Product   *catalogue.Labels `json:"product_name,omitempty"`
	SKU       *string           `json:"sku,omitempty"`
	Batch     *string           `json:"batch_number,omitempty"`
	Location  *catalogue.Labels `json:"storage_location,omitempty"`
	Condition *string           `json:"stock_condition,omitempty"`
	Time      *time.Time        `json:"movement_date_and_time,omitempty"`
	Kind      *string           `json:"movement_type,omitempty"`
	Ref       *string           `json:"reference_number,omitempty"`
	Source    *string           `json:"source_id,omitempty"`
	Origin    *string           `json:"original_movement_id,omitempty"`
	Unit      *string           `json:"unit_of_measure,omitempty"`
	Before    *string           `json:"quantity_before,omitempty"`
	Change    *string           `json:"quantity_change,omitempty"`
	After     *string           `json:"quantity_after,omitempty"`
	Cost      *string           `json:"unit_cost,omitempty"`
	Reason    *string           `json:"reason,omitempty"`
	Notes     *string           `json:"movement_notes,omitempty"`
	ActorID   *string           `json:"admin_id,omitempty"`
	Actor     *string           `json:"actor_name,omitempty"`
	CanOffset bool              `json:"can_offset"`
}

type MovementPage struct {
	Items []Movement `json:"items"`
	Next  *string    `json:"next_cursor"`
}

func (s Service) Movements(ctx context.Context, q MovementQuery) (MovementPage, error) {
	out := MovementPage{Items: []Movement{}}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	v, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		return out, err
	}
	if !v.Enabled("storage_location") {
		q.Location = ""
	}
	if !v.Enabled("movement_type") {
		q.Type = ""
	}
	if !v.Enabled("movement_date_and_time") {
		q.From, q.To = "", ""
	}
	if !v.Enabled("reference_number") {
		q.Reference = ""
	}
	rows, err := tx.QueryContext(ctx, `SELECT m.movement_id,m.product_id,m.batch_id,p.sku,
		p.product_name_english,p.product_name_sinhala,p.product_name_tamil,b.batch_number,
		l.storage_location_name,l.storage_location_name_sinhala,l.storage_location_name_tamil,
		m.stock_condition,m.movement_date_and_time,m.movement_type,m.reference_number,p.unit_of_measure,
		m.quantity_before::text,m.quantity_change::text,m.quantity_after::text,m.unit_cost::text,
		m.reason,m.notes,m.admin_id,a.full_name
	FROM stock_movements m JOIN products p USING (product_id) JOIN stock_batches b USING (batch_id,product_id)
	JOIN stock_locations l USING (storage_location_id) JOIN admin_accounts a USING (admin_id)
	WHERE ($1 = '' OR ($2 AND strpos(lower(p.sku),lower($1)) > 0) OR ($3 AND strpos(lower(p.barcode),lower($1)) > 0)
		OR ($4 AND (strpos(lower(p.product_name_english),lower($1)) > 0
			OR strpos(lower(p.product_name_sinhala),lower($1)) > 0 OR strpos(lower(p.product_name_tamil),lower($1)) > 0))
		OR ($5 AND strpos(lower(b.batch_number),lower($1)) > 0))
		AND (nullif($6,'') IS NULL OR m.product_id = nullif($6,'')::uuid)
		AND (nullif($7,'') IS NULL OR m.batch_id = nullif($7,'')::uuid)
		AND (nullif($8,'') IS NULL OR m.storage_location_id = nullif($8,'')::uuid)
		AND ($9 = '' OR m.movement_type = $9)
		AND (nullif($10,'') IS NULL OR m.movement_date_and_time >= nullif($10,'')::date::timestamp AT TIME ZONE 'Asia/Colombo')
		AND (nullif($11,'') IS NULL OR m.movement_date_and_time < (nullif($11,'')::date + 1)::timestamp AT TIME ZONE 'Asia/Colombo')
		AND ($12 = '' OR strpos(lower(m.reference_number),lower($12)) > 0)
		AND (nullif($13,'') IS NULL OR m.movement_id = nullif($13,'')::uuid)
		AND (nullif($14,'') IS NULL OR (m.movement_date_and_time,m.movement_id) < (
			SELECT movement_date_and_time,movement_id FROM stock_movements WHERE movement_id = nullif($14,'')::uuid))
	ORDER BY m.movement_date_and_time DESC,m.movement_id DESC LIMIT $15`,
		q.Search, v.Enabled("sku"), v.Enabled("barcode"), v.Enabled("product_name"), v.Enabled("batch_number"),
		q.Product, q.Batch, q.Location, q.Type, q.From, q.To, q.Reference, q.Movement, q.Cursor, q.Limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(out.Items) == q.Limit {
			out.Next = &out.Items[q.Limit-1].ID
			break
		}
		var m Movement
		var product, location catalogue.Labels
		if err := rows.Scan(&m.ID, &m.ProductID, &m.BatchID, &m.SKU, &product.English, &product.Sinhala, &product.Tamil,
			&m.Batch, &location.English, &location.Sinhala, &location.Tamil, &m.Condition, &m.Time, &m.Kind, &m.Ref, &m.Unit,
			&m.Before, &m.Change, &m.After, &m.Cost, &m.Reason, &m.Notes, &m.ActorID, &m.Actor); err != nil {
			return out, err
		}
		m.Product, m.Location = &product, &location
		parts := strings.Split(*m.Ref, ":")
		if len(parts) >= 2 && receiptUUID.MatchString(parts[1]) {
			m.Source = &parts[1]
		}
		if len(parts) == 4 && (parts[2] == "offset" || parts[2] == "issue") && receiptUUID.MatchString(parts[3]) {
			m.Origin = &parts[3]
		}
		m.CanOffset = v.Enabled("movement_id") && v.Enabled("movement_type") && v.Enabled("reason") &&
			(*m.Kind == "adjustment" || *m.Kind == "loss") && parts[0] == "adjustment" && m.Origin == nil
		for key, field := range map[string]**string{
			"product_id": &m.ProductID, "sku": &m.SKU, "batch_number": &m.Batch, "stock_condition": &m.Condition,
			"movement_type": &m.Kind, "reference_number": &m.Ref, "unit_of_measure": &m.Unit,
			"quantity_before": &m.Before, "quantity_change": &m.Change, "quantity_after": &m.After,
			"unit_cost": &m.Cost, "reason": &m.Reason, "movement_notes": &m.Notes, "admin_id": &m.ActorID,
		} {
			mask(v, key, field)
		}
		mask(v, "admin_id", &m.Actor)
		mask(v, "reference_number", &m.Source)
		mask(v, "reference_number", &m.Origin)
		mask(v, "product_name", &m.Product)
		mask(v, "storage_location", &m.Location)
		mask(v, "movement_date_and_time", &m.Time)
		out.Items = append(out.Items, m)
	}
	if err := rows.Close(); err != nil {
		return out, err
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	return out, tx.Commit()
}
