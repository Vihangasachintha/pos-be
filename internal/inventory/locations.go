package inventory

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/settings"
)

const DefaultLocationID = "00000000-0000-4000-8000-000000000001"

var (
	ErrDuplicateLocation = errors.New("duplicate stock location")
	ErrOccupiedLocation  = errors.New("occupied stock location")
	ErrDefaultLocation   = errors.New("default stock location must remain active")
)

var locationNameKeys = [...]string{
	"storage_location_name_english", "storage_location_name_sinhala", "storage_location_name_tamil",
}

type Service struct{ db *sql.DB }

func New(db *sql.DB) Service { return Service{db} }

type Location struct {
	ID       string  `json:"id"`
	Name     *string `json:"storage_location_name,omitempty"`
	English  *string `json:"storage_location_name_english,omitempty"`
	Sinhala  *string `json:"storage_location_name_sinhala,omitempty"`
	Tamil    *string `json:"storage_location_name_tamil,omitempty"`
	Status   *string `json:"location_status,omitempty"`
	Default  bool    `json:"is_default"`
	Revision string  `json:"revision"`
}

type LocationPage struct {
	Items []Location `json:"items"`
	Next  *string    `json:"next_cursor"`
}

type LocationChange struct {
	English, Sinhala, Tamil, Status *string
}

func locationLabels(v settings.Visibility, labels catalogue.Labels) catalogue.Labels {
	mask(v, locationNameKeys[0], &labels.English)
	mask(v, locationNameKeys[1], &labels.Sinhala)
	mask(v, locationNameKeys[2], &labels.Tamil)
	return labels
}

func firstLocationName(labels catalogue.Labels) *string {
	for _, name := range []*string{labels.English, labels.Sinhala, labels.Tamil} {
		if name != nil {
			return name
		}
	}
	return nil
}

func nameVisible(v settings.Visibility) bool {
	for _, key := range locationNameKeys {
		if v.Enabled(key) {
			return true
		}
	}
	return false
}

type scanner interface{ Scan(...any) error }

func scanLocation(row scanner) (Location, error) {
	var location Location
	err := row.Scan(&location.ID, &location.English, &location.Sinhala, &location.Tamil, &location.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return location, database.ErrNotFound
	}
	if err != nil {
		return location, err
	}
	location.Default = location.ID == DefaultLocationID
	location.Revision, err = database.Revision(location)
	return location, err
}

func visibleLocation(item Location, v settings.Visibility) Location {
	labels := locationLabels(v, catalogue.Labels{English: item.English, Sinhala: item.Sinhala, Tamil: item.Tamil})
	item.English, item.Sinhala, item.Tamil = labels.English, labels.Sinhala, labels.Tamil
	item.Name = firstLocationName(labels)
	if !v.Enabled("location_status") {
		item.Status = nil
	}
	return item
}

const locationColumns = "storage_location_id, storage_location_name, storage_location_name_sinhala, storage_location_name_tamil, location_status"

func (s Service) Locations(ctx context.Context, query, cursor string, active bool, limit int) (LocationPage, error) {
	out := LocationPage{Items: []Location{}}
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
		return out, tx.Commit()
	}
	query = strings.TrimSpace(query)
	if !nameVisible(v) {
		query = ""
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+locationColumns+` FROM stock_locations
		WHERE (NOT $1 OR location_status = 'active')
		  AND ($2 = ''
		    OR ($5 AND strpos(catalogue_normalized_label(storage_location_name), catalogue_normalized_label($2)) > 0)
		    OR ($6 AND strpos(catalogue_normalized_label(storage_location_name_sinhala), catalogue_normalized_label($2)) > 0)
		    OR ($7 AND strpos(catalogue_normalized_label(storage_location_name_tamil), catalogue_normalized_label($2)) > 0))
		  AND (nullif($3, '') IS NULL OR storage_location_id > nullif($3, '')::uuid)
		ORDER BY storage_location_id LIMIT $4`, active, query, cursor, limit+1,
		v.Enabled(locationNameKeys[0]), v.Enabled(locationNameKeys[1]), v.Enabled(locationNameKeys[2]))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scanLocation(rows)
		if err != nil {
			return out, err
		}
		if len(out.Items) == limit {
			out.Next = &out.Items[limit-1].ID
			break
		}
		out.Items = append(out.Items, visibleLocation(item, v))
	}
	if err := rows.Close(); err != nil {
		return out, err
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s Service) SaveLocation(ctx context.Context, actor, requestID, id, revision string, change LocationChange) (Location, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Location{}, err
	}
	defer tx.Rollback()
	if err := settings.LockConfiguration(ctx, tx, false); err != nil {
		return Location{}, err
	}
	v, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		return Location{}, err
	}
	if !v.Enabled("storage_location") {
		return Location{}, database.HiddenField("storage_location")
	}
	item := Location{Status: new("active")}
	if id != "" {
		item, err = scanLocation(tx.QueryRowContext(ctx, "SELECT "+locationColumns+
			" FROM stock_locations WHERE storage_location_id = $1 FOR UPDATE", id))
		if err != nil {
			return item, err
		}
		if revision != item.Revision {
			return item, database.ErrStale
		}
	}
	var fields []string
	for i, field := range [...]struct {
		input *string
		dest  **string
	}{{change.English, &item.English}, {change.Sinhala, &item.Sinhala}, {change.Tamil, &item.Tamil}} {
		if field.input == nil {
			continue
		}
		key := locationNameKeys[i]
		if !v.Enabled(key) {
			return item, database.HiddenField(key)
		}
		name := strings.TrimSpace(*field.input)
		if !validText(name, 120) {
			return item, database.InvalidField(key)
		}
		*field.dest = nil
		if name != "" {
			*field.dest = &name
		}
		fields = append(fields, key)
	}
	if item.English == nil && item.Sinhala == nil && item.Tamil == nil {
		return item, database.InvalidField("storage_location")
	}
	if change.Status != nil {
		if !v.Enabled("location_status") {
			return item, database.HiddenField("location_status")
		}
		if *change.Status != "active" && *change.Status != "inactive" {
			return item, database.InvalidField("location_status")
		}
		if item.Default && *change.Status == "inactive" {
			return item, ErrDefaultLocation
		}
		item.Status = change.Status
		fields = append(fields, "location_status")
	}
	action := "stock_location_created"
	if id == "" {
		item, err = scanLocation(tx.QueryRowContext(ctx, `INSERT INTO stock_locations
			(storage_location_name, storage_location_name_sinhala, storage_location_name_tamil, location_status)
			VALUES ($1, $2, $3, $4) RETURNING `+locationColumns, item.English, item.Sinhala, item.Tamil, item.Status))
	} else {
		action = "stock_location_updated"
		item, err = scanLocation(tx.QueryRowContext(ctx, `UPDATE stock_locations
			SET storage_location_name = $2, storage_location_name_sinhala = $3, storage_location_name_tamil = $4,
				location_status = $5 WHERE storage_location_id = $1
			RETURNING `+locationColumns, id, item.English, item.Sinhala, item.Tamil, item.Status))
	}
	if err != nil {
		return item, locationWriteError(err)
	}
	if err := database.Audit(ctx, tx, requestID, action, &actor, "stock_location", &item.ID, fields...); err != nil {
		return item, err
	}
	return visibleLocation(item, v), tx.Commit()
}

func validText(value string, max int) bool {
	return utf8.ValidString(value) && utf8.RuneCountInString(value) <= max && !strings.ContainsFunc(value, unicode.IsControl)
}

func locationWriteError(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.ConstraintName {
		case "stock_location_name_unique", "stock_location_sinhala_name_unique", "stock_location_tamil_name_unique":
			return ErrDuplicateLocation
		case "stock_location_occupied":
			return ErrOccupiedLocation
		}
	}
	return err
}
