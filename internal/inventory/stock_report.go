package inventory

import (
	"context"
	"database/sql"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/settings"
)

type RestockingRow struct {
	ID        string            `json:"id"`
	Name      *catalogue.Labels `json:"product_name,omitempty"`
	SKU       *string           `json:"sku,omitempty"`
	Available *string           `json:"available_stock,omitempty"`
	Minimum   *string           `json:"minimum_stock_quantity,omitempty"`
	Unit      *string           `json:"unit_of_measure,omitempty"`
}

type ExpiringRow struct {
	Product   string            `json:"product_id"`
	Batch     string            `json:"batch_id"`
	Name      *catalogue.Labels `json:"product_name,omitempty"`
	Number    *string           `json:"batch_number,omitempty"`
	Expiry    *string           `json:"expiry_date,omitempty"`
	Days      *int              `json:"days_until_expiry,omitempty"`
	Remaining *string           `json:"remaining_quantity,omitempty"`
	Unit      *string           `json:"unit_of_measure,omitempty"`
}

type StockReport struct {
	NearProducts *int            `json:"products_near_expiry,omitempty"`
	Restocking   []RestockingRow `json:"restocking"`
	Expiring     []ExpiringRow   `json:"expiring"`
}

// ExpiryWarningDays uses the recipient?s window even when alert delivery is disabled.
func ExpiryWarningDays(ctx context.Context, tx interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, actor string) (int, error) {
	var days int
	err := tx.QueryRowContext(ctx, `SELECT coalesce(
        (SELECT expiry_warning_days FROM notification_settings WHERE admin_id = $1), $2)`, actor, DefaultWarningDays).Scan(&days)
	return days, err
}

func StockSnapshot(ctx context.Context, tx *sql.Tx, v settings.Visibility, actor string, limit int) (StockReport, error) {
	out := StockReport{Restocking: []RestockingRow{}, Expiring: []ExpiringRow{}}
	days, err := ExpiryWarningDays(ctx, tx, actor)
	if err != nil {
		return out, err
	}
	low := OverviewQuery{Status: "low", WarningDays: days}
	rows, err := tx.QueryContext(ctx, overviewSource+`
        SELECT product_id,product_name_english,product_name_sinhala,product_name_tamil,
            sku,available::text,minimum_stock_quantity::text,unit_of_measure
        FROM filtered ORDER BY stock_update DESC,product_id DESC LIMIT $22`, append(low.args(v, true), limit)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item RestockingRow
		var name catalogue.Labels
		if err := rows.Scan(&item.ID, &name.English, &name.Sinhala, &name.Tamil,
			&item.SKU, &item.Available, &item.Minimum, &item.Unit); err != nil {
			return out, err
		}
		item.Name = &name
		mask(v, "product_name", &item.Name)
		mask(v, "sku", &item.SKU)
		mask(v, "available_stock", &item.Available)
		mask(v, "minimum_stock_quantity", &item.Minimum)
		mask(v, "unit_of_measure", &item.Unit)
		out.Restocking = append(out.Restocking, item)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}

	near := OverviewQuery{ExpiryStatus: "near", WarningDays: days}
	args := near.args(v, true)
	if v.Enabled("products_near_expiry") {
		if err := tx.QueryRowContext(ctx, overviewSource+` SELECT count(*) FROM filtered`, args...).Scan(&out.NearProducts); err != nil {
			return out, err
		}
	}
	batches, err := tx.QueryContext(ctx, overviewSource+`
        SELECT p.product_id,s.batch_id,p.product_name_english,p.product_name_sinhala,p.product_name_tamil,
            s.batch_number,s.expiry_date::text,s.days_until,sum(s.on_hand_quantity)::text,p.unit_of_measure
        FROM scoped s JOIN filtered p USING (product_id)
        GROUP BY p.product_id,s.batch_id,p.product_name_english,p.product_name_sinhala,p.product_name_tamil,
            s.batch_number,s.expiry_date,s.days_until,p.unit_of_measure
        ORDER BY s.expiry_date,s.batch_id LIMIT $22`, append(args, limit)...)
	if err != nil {
		return out, err
	}
	defer batches.Close()
	for batches.Next() {
		var item ExpiringRow
		var name catalogue.Labels
		if err := batches.Scan(&item.Product, &item.Batch, &name.English, &name.Sinhala, &name.Tamil,
			&item.Number, &item.Expiry, &item.Days, &item.Remaining, &item.Unit); err != nil {
			return out, err
		}
		item.Name = &name
		mask(v, "product_name", &item.Name)
		mask(v, "batch_number", &item.Number)
		mask(v, "expiry_date", &item.Expiry)
		mask(v, "days_until_expiry", &item.Days)
		mask(v, "remaining_quantity", &item.Remaining)
		mask(v, "unit_of_measure", &item.Unit)
		out.Expiring = append(out.Expiring, item)
	}
	return out, batches.Err()
}
