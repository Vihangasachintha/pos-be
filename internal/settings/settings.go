package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	reference "herathsuperpos/backend/docs/superpos"
	"herathsuperpos/backend/internal/database"
)

type Service struct{ db *sql.DB }

func New(db *sql.DB) Service { return Service{db} }

type Placement struct {
	Row     int    `json:"row"`
	Page    string `json:"page"`
	Section string `json:"section"`
	Key     string `json:"key"`
}

type workbook struct {
	Hash     string `json:"sha256"`
	Controls []struct {
		Key   string `json:"key"`
		Group string `json:"group"`
		Label string `json:"label"`
	} `json:"Admin controls"`
	Placements []Placement `json:"Page fields"`
}

var registry = func() workbook {
	var data workbook
	if err := json.Unmarshal([]byte(reference.Fields), &data); err != nil {
		panic(err)
	}
	return data
}()

var parent = map[string]string{
	"storage_location_name_english": "storage_location",
	"storage_location_name_sinhala": "storage_location",
	"storage_location_name_tamil":   "storage_location",
	"location_status":               "storage_location",
}

type Field struct {
	Key     string `json:"key"`
	Group   string `json:"group"`
	English string `json:"name_english"`
	Sinhala string `json:"name_sinhala"`
	Tamil   string `json:"name_tamil"`
	Enabled bool   `json:"enabled"`
	Parent  string `json:"requires,omitempty"`
}

type Fields struct {
	Revision   string      `json:"revision"`
	Version    string      `json:"placement_version"`
	Fields     []Field     `json:"fields"`
	Placements []Placement `json:"placements"`
}

type FieldChange struct {
	Key     string
	Enabled bool
}

type fieldRow struct {
	Field
	By *string
	At time.Time
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func readFields(ctx context.Context, db queryer) (Fields, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT field_key, field_name_english, field_name_sinhala, field_name_tamil,
			enabled, updated_by, updated_at FROM field_settings ORDER BY field_key`)
	if err != nil {
		return Fields{}, err
	}
	defer rows.Close()
	found := make(map[string]fieldRow, len(registry.Controls))
	for rows.Next() {
		var field fieldRow
		if err := rows.Scan(&field.Key, &field.English, &field.Sinhala, &field.Tamil, &field.Enabled, &field.By, &field.At); err != nil {
			return Fields{}, err
		}
		found[field.Key] = field
	}
	if err := rows.Err(); err != nil {
		return Fields{}, err
	}

	out := Fields{
		Version: "v1:" + registry.Hash, Placements: registry.Placements,
		Fields: make([]Field, 0, len(registry.Controls)),
	}
	revision := make([]fieldRow, 0, len(registry.Controls))
	for _, control := range registry.Controls {
		field, ok := found[control.Key]
		if !ok {
			return Fields{}, fmt.Errorf("missing configured field %s", control.Key)
		}
		field.Group, field.Parent = control.Group, parent[field.Key]
		out.Fields = append(out.Fields, field.Field)
		revision = append(revision, field)
	}
	out.Revision, err = database.Revision(revision)
	return out, err
}

func (s Service) Fields(ctx context.Context) (Fields, error) {
	return readFields(ctx, s.db)
}

// LockConfiguration serializes settings writes and holds configuration stable for dependent writes.
func LockConfiguration(ctx context.Context, tx *sql.Tx, write bool) error {
	query := "SELECT true FROM language_settings FOR SHARE"
	if write {
		query = "SELECT true FROM language_settings FOR UPDATE"
	}
	var exists bool
	return tx.QueryRowContext(ctx, query).Scan(&exists)
}

func (s Service) UpdateFields(ctx context.Context, actor, requestID, revision string, changes []FieldChange) (Fields, error) {
	if len(changes) == 0 || len(changes) > len(registry.Controls) {
		return Fields{}, database.InvalidField("changes")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Fields{}, err
	}
	defer tx.Rollback()
	if err := LockConfiguration(ctx, tx, true); err != nil {
		return Fields{}, err
	}
	current, err := readFields(ctx, tx)
	if err != nil {
		return Fields{}, err
	}
	if current.Revision != revision {
		return Fields{}, database.ErrStale
	}
	known := make(map[string]bool, len(current.Fields))
	for _, field := range current.Fields {
		known[field.Key] = field.Enabled
	}
	seen := make(map[string]bool, len(changes))
	writes := make([]string, 0, len(changes))
	for _, change := range changes {
		previous, ok := known[change.Key]
		if !ok || seen[change.Key] {
			return Fields{}, database.InvalidField("changes")
		}
		seen[change.Key] = true
		if previous != change.Enabled {
			writes = append(writes, change.Key)
		}
	}
	if len(writes) > 0 {
		slices.Sort(writes)
		result, err := tx.ExecContext(ctx, `
			UPDATE field_settings SET enabled = NOT enabled, updated_by = $2, updated_at = clock_timestamp()
			WHERE field_key = ANY($1::text[])`, writes, actor)
		if err != nil {
			return Fields{}, err
		}
		count, err := result.RowsAffected()
		if err != nil || count != int64(len(writes)) {
			return Fields{}, fmt.Errorf("apply field change set: expected %d rows, changed %d (%v)", len(writes), count, err)
		}
		if err := database.Audit(ctx, tx, requestID, "field_settings_updated", &actor, "field_settings", nil, writes...); err != nil {
			return Fields{}, err
		}
		current, err = readFields(ctx, tx)
		if err != nil {
			return Fields{}, err
		}
	}
	return current, tx.Commit()
}

type Visibility map[string]bool

func (v Visibility) Enabled(key string) bool {
	return v[key] && (parent[key] == "" || v[parent[key]])
}

// ReadVisibility uses the caller's transaction when visibility must agree with a read or write.
func ReadVisibility(ctx context.Context, db queryer) (Visibility, error) {
	rows, err := db.QueryContext(ctx, "SELECT field_key, enabled FROM field_settings")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	visible := make(Visibility, len(registry.Controls))
	for rows.Next() {
		var key string
		var enabled bool
		if err := rows.Scan(&key, &enabled); err != nil {
			return nil, err
		}
		visible[key] = enabled
	}
	return visible, rows.Err()
}

type LanguageOptions struct {
	Default string `json:"default_language"`
	English bool   `json:"english_enabled"`
	Sinhala bool   `json:"sinhala_enabled"`
	Tamil   bool   `json:"tamil_enabled"`
}

func (l LanguageOptions) Enabled(language string) bool {
	switch language {
	case "en":
		return l.English
	case "si":
		return l.Sinhala
	case "ta":
		return l.Tamil
	default:
		return false
	}
}

type Languages struct {
	LanguageOptions
	Revision string `json:"revision"`
}

type rowQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func ReadLanguages(ctx context.Context, db rowQueryer) (Languages, error) {
	var out Languages
	err := db.QueryRowContext(ctx, `
		SELECT default_language, english_enabled, sinhala_enabled, tamil_enabled FROM language_settings
	`).Scan(&out.Default, &out.English, &out.Sinhala, &out.Tamil)
	if errors.Is(err, sql.ErrNoRows) {
		return Languages{}, errors.New("store language settings are missing")
	}
	if err != nil {
		return Languages{}, err
	}
	out.Revision, err = database.Revision(out.LanguageOptions)
	return out, err
}

func (s Service) Languages(ctx context.Context) (Languages, error) {
	return ReadLanguages(ctx, s.db)
}

func (s Service) UpdateLanguages(ctx context.Context, actor, requestID string, requested Languages) (Languages, error) {
	if !requested.Enabled(requested.Default) {
		return Languages{}, database.InvalidField("default_language")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Languages{}, err
	}
	defer tx.Rollback()
	if err := LockConfiguration(ctx, tx, true); err != nil {
		return Languages{}, err
	}
	current, err := ReadLanguages(ctx, tx)
	if err != nil {
		return Languages{}, err
	}
	if current.Revision != requested.Revision {
		return Languages{}, database.ErrStale
	}
	if current.LanguageOptions == requested.LanguageOptions {
		return current, tx.Commit()
	}
	if err := database.ExpectOne(tx.ExecContext(ctx, `
		UPDATE language_settings SET default_language = $1, english_enabled = $2,
			sinhala_enabled = $3, tamil_enabled = $4`, requested.Default, requested.English, requested.Sinhala, requested.Tamil)); err != nil {
		return Languages{}, err
	}
	if err := database.Audit(ctx, tx, requestID, "language_settings_updated", &actor, "language_settings", nil); err != nil {
		return Languages{}, err
	}
	saved, err := ReadLanguages(ctx, tx)
	if err != nil {
		return Languages{}, err
	}
	return saved, tx.Commit()
}
