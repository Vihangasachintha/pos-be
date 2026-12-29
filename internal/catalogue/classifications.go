package catalogue

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"

	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/settings"
)

type Directory struct {
	table, id, entity string
	keys              []string
}

var Categories = Directory{"categories", "category_id", "category", []string{
	"category_name_english", "category_name_sinhala", "category_name_tamil",
}}
var Brands = Directory{"brands", "brand_id", "brand", []string{"brand_name", "brand_name_sinhala", "brand_name_tamil"}}

type Classification struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
	Labels
	Name         *string `json:"brand_name,omitempty"`
	BrandSinhala *string `json:"brand_name_sinhala,omitempty"`
	BrandTamil   *string `json:"brand_name_tamil,omitempty"`
}

type DirectoryPage struct {
	Items []Classification `json:"items"`
	Total int              `json:"total"`
	Next  *string          `json:"next_cursor"`
}

func categoryNamesVisible(v settings.Visibility) bool {
	for _, key := range Categories.keys {
		if v.Enabled(key) {
			return true
		}
	}
	return false
}

func (d Directory) fields(x *Classification) []**string {
	if d.entity == "brand" {
		return []**string{&x.Name, &x.BrandSinhala, &x.BrandTamil}
	}
	return []**string{&x.English, &x.Sinhala, &x.Tamil}
}

func (d Directory) fieldEnabled(v settings.Visibility, key string) bool {
	if d.entity == "brand" {
		return v.Enabled("brand_name")
	}
	return v.Enabled(key)
}

func (d Directory) visible(x Classification, v settings.Visibility) Classification {
	for i, target := range d.fields(&x) {
		if !d.fieldEnabled(v, d.keys[i]) {
			*target = nil
		}
	}
	return x
}

func (d Directory) scan(row scanner) (Classification, error) {
	var x Classification
	args := []any{&x.ID}
	for _, value := range d.fields(&x) {
		args = append(args, value)
	}
	if err := row.Scan(args...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = database.ErrNotFound
		}
		return x, err
	}
	var err error
	x.Revision, err = database.Revision(x)
	return x, err
}

func (d Directory) columns() string {
	return d.id + ", " + strings.Join(d.keys, ", ")
}

func (d Directory) count(ctx context.Context, tx *sql.Tx) (int, error) {
	var count int
	err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+d.table).Scan(&count)
	return count, err
}

func CategoryCount(ctx context.Context, tx *sql.Tx) (int, error) {
	return Categories.count(ctx, tx)
}

func (c Catalogue) Directory(ctx context.Context, d Directory, filter Filter) (DirectoryPage, error) {
	tx, v, err := c.read(ctx)
	if err != nil {
		return DirectoryPage{}, err
	}
	defer tx.Rollback()
	out := DirectoryPage{Items: []Classification{}}
	var terms []string
	for _, key := range d.keys {
		if d.fieldEnabled(v, key) {
			terms = append(terms, "strpos(catalogue_normalized_label("+key+"), catalogue_normalized_label($1)) > 0")
		}
	}
	if len(terms) == 0 {
		return out, tx.Commit()
	}
	where := " FROM " + d.table + " WHERE ($1 = '' OR " + strings.Join(terms, " OR ") + ")"
	q := strings.TrimSpace(filter.Query)
	var countErr error
	if q == "" {
		out.Total, countErr = d.count(ctx, tx)
	} else {
		countErr = tx.QueryRowContext(ctx, "SELECT count(*)"+where, q).Scan(&out.Total)
	}
	if countErr != nil {
		return out, countErr
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+d.columns()+where+
		" AND ($2::uuid IS NULL OR "+d.id+" > $2) ORDER BY "+d.id+" LIMIT $3", q, filter.Cursor, filter.Limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		x, err := d.scan(rows)
		if err != nil {
			return out, err
		}
		if len(out.Items) == filter.Limit {
			out.Next = &out.Items[len(out.Items)-1].ID
			break
		}
		out.Items = append(out.Items, d.visible(x, v))
	}
	if err := rows.Close(); err != nil {
		return out, err
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (d Directory) get(ctx context.Context, tx *sql.Tx, id string) (Classification, error) {
	return d.scan(tx.QueryRowContext(ctx, "SELECT "+d.columns()+" FROM "+d.table+" WHERE "+d.id+" = $1", id))
}

func (c Catalogue) SaveClassification(ctx context.Context, d Directory, actor, requestID, id, revision string, changes map[string]string) (Classification, error) {
	tx, v, err := c.write(ctx)
	if err != nil {
		return Classification{}, err
	}
	defer tx.Rollback()
	var x Classification
	if id != "" {
		x, err = d.get(ctx, tx, id)
		if err != nil {
			return x, err
		}
		if x.Revision != revision {
			return x, database.ErrStale
		}
	}
	targets := d.fields(&x)
	fields := make([]string, 0, len(changes))
	hasName := false
	for i, key := range d.keys {
		if value, supplied := changes[key]; supplied {
			if !d.fieldEnabled(v, key) {
				return x, database.HiddenField(key)
			}
			fields = append(fields, key)
			*targets[i], err = cleanText(key, strings.Join(strings.Fields(value), " "), 120, false)
			if err != nil {
				return x, err
			}
		}
		hasName = hasName || *targets[i] != nil
	}
	if !hasName || (d.entity == "brand" && x.Name == nil) {
		return x, database.InvalidField(d.keys[0])
	}
	args := make([]any, 0, len(targets)+1)
	var values, assignments []string
	for i, target := range targets {
		value := "$" + strconv.Itoa(i+1)
		args = append(args, *target)
		values = append(values, value)
		assignments = append(assignments, d.keys[i]+" = "+value)
	}
	query, action := "INSERT INTO "+d.table+" ("+strings.Join(d.keys, ", ")+") VALUES ("+strings.Join(values, ", ")+")", d.entity+"_created"
	if id != "" {
		query, action = "UPDATE "+d.table+" SET "+strings.Join(assignments, ", ")+" WHERE "+d.id+" = $"+strconv.Itoa(len(args)+1), d.entity+"_updated"
		args = append(args, id)
	}
	saved, err := d.scan(tx.QueryRowContext(ctx, query+" RETURNING "+d.columns(), args...))
	if err != nil {
		return x, catalogueWriteError(err)
	}
	if err := database.Audit(ctx, tx, requestID, action, &actor, d.entity, &saved.ID, fields...); err != nil {
		return x, err
	}
	return d.visible(saved, v), tx.Commit()
}

func directoryManageable(d Directory, v settings.Visibility) bool {
	return (d.entity == "category" && categoryNamesVisible(v)) || (d.entity == "brand" && v.Enabled("brand_name"))
}

func (c Catalogue) DeleteClassification(ctx context.Context, d Directory, actor, requestID, id, revision string) error {
	tx, v, err := c.write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !directoryManageable(d, v) {
		return database.HiddenField(d.keys[0])
	}
	source, err := d.get(ctx, tx, id)
	if err != nil {
		return err
	}
	if source.Revision != revision {
		return database.ErrStale
	}
	if err := database.ExpectOne(tx.ExecContext(ctx, "DELETE FROM "+d.table+" WHERE "+d.id+" = $1", id)); err != nil {
		var invalid database.InvalidField
		if errors.As(catalogueWriteError(err), &invalid) {
			return ErrReferenced
		}
		return err
	}
	if err := database.Audit(ctx, tx, requestID, d.entity+"_deleted", &actor, d.entity, &id); err != nil {
		return err
	}
	return tx.Commit()
}

type Reassignment struct {
	Total    int    `json:"total"`
	Revision string `json:"revision"`
}

func (d Directory) reassignment(ctx context.Context, tx *sql.Tx, v settings.Visibility, id, target string) (Reassignment, error) {
	var out Reassignment
	if !directoryManageable(d, v) || !v.Enabled(d.entity) {
		return out, database.HiddenField(d.id)
	}
	source, err := d.get(ctx, tx, id)
	if err != nil {
		return out, err
	}
	destination, err := d.get(ctx, tx, target)
	if err != nil {
		return out, err
	}
	if source.ID == destination.ID {
		return out, database.InvalidField("target_id")
	}
	var membership string
	if err := tx.QueryRowContext(ctx, "SELECT count(*), coalesce(string_agg(product_id::text, ',' ORDER BY product_id), '')"+
		" FROM products WHERE "+d.id+" = $1", id).Scan(&out.Total, &membership); err != nil {
		return out, err
	}
	out.Revision, err = database.Revision([]string{source.Revision, destination.Revision, membership})
	return out, err
}

func (c Catalogue) PreviewReassignment(ctx context.Context, d Directory, id, target string) (Reassignment, error) {
	tx, v, err := c.read(ctx)
	if err != nil {
		return Reassignment{}, err
	}
	defer tx.Rollback()
	out, err := d.reassignment(ctx, tx, v, id, target)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (c Catalogue) Reassign(ctx context.Context, d Directory, actor, requestID, id, target, revision string) (Reassignment, error) {
	tx, v, err := c.write(ctx)
	if err != nil {
		return Reassignment{}, err
	}
	defer tx.Rollback()
	out, err := d.reassignment(ctx, tx, v, id, target)
	if err != nil {
		return out, err
	}
	if revision != out.Revision {
		return out, database.ErrStale
	}
	result, err := tx.ExecContext(ctx, "WITH affected AS MATERIALIZED (SELECT product_id FROM products WHERE "+d.id+
		" = $1 ORDER BY product_id FOR UPDATE) UPDATE products p SET "+d.id+
		" = $2, updated_at = clock_timestamp() FROM affected WHERE p.product_id = affected.product_id", id, target)
	if err != nil {
		return out, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return out, err
	}
	if count != int64(out.Total) {
		return out, database.ErrStale
	}
	if err := database.Audit(ctx, tx, requestID, d.entity+"_reassigned", &actor, d.entity, &id, d.id); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

// ClassificationFields is the request allowlist shared by the two directories.
func (d Directory) ClassificationFields() []string { return slices.Clone(d.keys) }
