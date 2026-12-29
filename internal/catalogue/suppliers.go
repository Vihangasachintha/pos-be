package catalogue

import (
	"context"
	"database/sql"
	"errors"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/settings"
)

type Suppliers struct{ db *sql.DB }

func NewSuppliers(db *sql.DB) Suppliers { return Suppliers{db} }

var ErrDuplicate = errors.New("possible duplicate supplier")

const supplierDataColumns = `supplier_name, company_name, contact_person, phone_number,
	alternative_phone_number, email_address, street_address, city, supplier_status, notes`
const supplierColumns = "supplier_id, " + supplierDataColumns

type Supplier struct {
	ID               string  `json:"id"`
	Revision         string  `json:"revision"`
	Name             *string `json:"supplier_name,omitempty"`
	Company          *string `json:"company_name,omitempty"`
	Contact          *string `json:"contact_person,omitempty"`
	Phone            *string `json:"phone_number,omitempty"`
	AlternativePhone *string `json:"alternative_phone_number,omitempty"`
	Email            *string `json:"email_address,omitempty"`
	Street           *string `json:"street_address,omitempty"`
	City             *string `json:"city,omitempty"`
	Status           *string `json:"supplier_status,omitempty"`
	Notes            *string `json:"notes,omitempty"`
}

func (s *Supplier) values() map[string]**string {
	return map[string]**string{
		"supplier_name": &s.Name, "company_name": &s.Company, "contact_person": &s.Contact,
		"phone_number": &s.Phone, "alternative_phone_number": &s.AlternativePhone,
		"email_address": &s.Email, "street_address": &s.Street, "city": &s.City,
		"supplier_status": &s.Status, "notes": &s.Notes,
	}
}

func (s Supplier) visible(visibility settings.Visibility) Supplier {
	for key, target := range s.values() {
		if !visibility.Enabled(visibilityKey(key)) {
			*target = nil
		}
	}
	return s
}

// Supplier ID stays in the API as a resource identity. Views decide whether to render it.
func visibilityKey(key string) string {
	if key == "notes" {
		return "supplier_notes"
	}
	return key
}

type scanner interface{ Scan(...any) error }

func scanSupplier(row scanner) (Supplier, error) {
	var s Supplier
	err := row.Scan(&s.ID, &s.Name, &s.Company, &s.Contact, &s.Phone,
		&s.AlternativePhone, &s.Email, &s.Street, &s.City, &s.Status, &s.Notes)
	if errors.Is(err, sql.ErrNoRows) {
		return s, database.ErrNotFound
	}
	if err != nil {
		return s, err
	}
	s.Revision, err = database.Revision(s)
	return s, err
}

type Page struct {
	Items []Supplier `json:"items"`
	Total int        `json:"total"`
	Next  *string    `json:"next_cursor"`
}

type Choice struct {
	ID      string  `json:"id"`
	Name    *string `json:"supplier_name,omitempty"`
	Company *string `json:"company_name,omitempty"`
}

type Lookup struct {
	Items []Choice `json:"items"`
	Total int      `json:"total"`
	Next  *string  `json:"next_cursor"`
}

type Filter struct {
	Query  string
	Status string
	Cursor *string
	Limit  int
}

var phonePattern = regexp.MustCompile(`^\+?[0-9][0-9 ()-]*$`)
var nonDigits = regexp.MustCompile(`[^0-9]`)

func phoneDigits(text string) string { return nonDigits.ReplaceAllString(text, "") }

// Query text is treated literally. Field visibility applies to search as well as display.
const supplierFilter = ` FROM suppliers WHERE ($1 = '' OR supplier_status = $1)
	AND ($2 = '' OR ($3 AND strpos(lower(supplier_name), lower($2)) > 0)
		OR ($4 AND strpos(lower(company_name), lower($2)) > 0)
		OR ($5 AND strpos(lower(email_address), lower($2)) > 0)
		OR ($6 AND $7 <> '' AND strpos(regexp_replace(phone_number, '[^0-9]', '', 'g'), $7) > 0))`

func countSuppliers(ctx context.Context, tx *sql.Tx, args []any) (int, error) {
	var count int
	err := tx.QueryRowContext(ctx, "SELECT count(*)"+supplierFilter, args...).Scan(&count)
	return count, err
}

func ActiveSupplierCount(ctx context.Context, tx *sql.Tx) (int, error) {
	return countSuppliers(ctx, tx, []any{"active", "", false, false, false, false, ""})
}

func (s Suppliers) List(ctx context.Context, filter Filter) (Page, error) {
	return s.list(ctx, filter, false)
}

func (s Suppliers) Lookup(ctx context.Context, filter Filter) (Lookup, error) {
	page, err := s.list(ctx, filter, true)
	out := Lookup{Items: make([]Choice, 0, len(page.Items)), Total: page.Total, Next: page.Next}
	for _, item := range page.Items {
		out.Items = append(out.Items, Choice{item.ID, item.Name, item.Company})
	}
	return out, err
}

func (s Suppliers) list(ctx context.Context, filter Filter, lookup bool) (Page, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return Page{}, err
	}
	defer tx.Rollback()
	visibility, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		return Page{}, err
	}
	if lookup {
		filter.Status = "active"
	} else if !visibility.Enabled("supplier_status") {
		filter.Status = ""
	}
	if filter.Limit < 1 || filter.Limit > 100 {
		return Page{}, database.InvalidField("limit")
	}

	query := strings.TrimSpace(filter.Query)
	var digits string
	if phonePattern.MatchString(query) {
		digits = phoneDigits(query)
	}
	args := []any{filter.Status, query, visibility.Enabled("supplier_name"), visibility.Enabled("company_name"),
		!lookup && visibility.Enabled("email_address"), !lookup && visibility.Enabled("phone_number"), digits}
	out := Page{Items: []Supplier{}}
	if out.Total, err = countSuppliers(ctx, tx, args); err != nil {
		return Page{}, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+supplierColumns+supplierFilter+
		" AND ($8::uuid IS NULL OR supplier_id > $8) ORDER BY supplier_id LIMIT $9", append(args, filter.Cursor, filter.Limit+1)...)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scanSupplier(rows)
		if err != nil {
			return Page{}, err
		}
		if len(out.Items) == filter.Limit {
			out.Next = &out.Items[filter.Limit-1].ID
			break
		}
		out.Items = append(out.Items, item.visible(visibility))
	}
	if err := rows.Close(); err != nil {
		return Page{}, err
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	return out, tx.Commit()
}

func (s Suppliers) Get(ctx context.Context, id string) (Supplier, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return Supplier{}, err
	}
	defer tx.Rollback()
	visibility, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		return Supplier{}, err
	}
	item, err := scanSupplier(tx.QueryRowContext(ctx, "SELECT "+supplierColumns+" FROM suppliers WHERE supplier_id = $1", id))
	if err != nil {
		return Supplier{}, err
	}
	return item.visible(visibility), tx.Commit()
}

// LockActiveSupplier checks purchase eligibility under a row lock held until the caller commits.
func LockActiveSupplier(ctx context.Context, tx *sql.Tx, id string) error {
	var status string
	err := tx.QueryRowContext(ctx, "SELECT supplier_status FROM suppliers WHERE supplier_id = $1 FOR SHARE", id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && status != "active") {
		return database.InvalidField("supplier_id")
	}
	return err
}

func normalizeSupplierField(key, value string) (*string, error) {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\r\n", "\n"))
	if key == "supplier_status" {
		if value != "active" && value != "inactive" {
			return nil, database.InvalidField(key)
		}
		return &value, nil
	}
	if value == "" {
		return nil, nil
	}
	limit := 120
	switch key {
	case "email_address":
		limit = 254
		parsed, err := mail.ParseAddress(value)
		if err != nil || parsed.Address != value || len(value) > limit {
			return nil, database.InvalidField(key)
		}
	case "phone_number", "alternative_phone_number":
		limit = 32
		if !phonePattern.MatchString(value) || len(phoneDigits(value)) < 7 || len(phoneDigits(value)) > 15 {
			return nil, database.InvalidField(key)
		}
	case "street_address":
		limit = 250
	case "notes":
		limit = 2000
	}
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > limit ||
		strings.ContainsFunc(value, func(r rune) bool {
			return unicode.IsControl(r) && !(key == "notes" && (r == '\n' || r == '\t'))
		}) {
		return nil, database.InvalidField(key)
	}
	return &value, nil
}

func duplicateSupplier(ctx context.Context, tx *sql.Tx, candidate Supplier) (bool, error) {
	if candidate.Company == nil {
		return false, nil
	}
	var match bool
	err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM suppliers
		WHERE ($1 = '' OR supplier_id <> nullif($1, '')::uuid)
			AND lower(regexp_replace(company_name, '[[:space:]]+', ' ', 'g')) =
				lower(regexp_replace($2, '[[:space:]]+', ' ', 'g'))
			AND (lower(contact_person) = lower($3) OR lower(email_address) = lower($4)
				OR regexp_replace(phone_number, '[^0-9]', '', 'g') = regexp_replace($5, '[^0-9]', '', 'g')
				OR regexp_replace(alternative_phone_number, '[^0-9]', '', 'g') = regexp_replace($6, '[^0-9]', '', 'g')))`,
		candidate.ID, candidate.Company, candidate.Contact, candidate.Email, candidate.Phone, candidate.AlternativePhone).Scan(&match)
	return match, err
}

func (s Suppliers) Save(ctx context.Context, actor, requestID, id, revision string, changes map[string]string, confirmed bool) (Supplier, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Supplier{}, err
	}
	defer tx.Rollback()
	if err := settings.LockConfiguration(ctx, tx, false); err != nil {
		return Supplier{}, err
	}
	// Serialize duplicate checks with directory edits, including changes to the company/contact pair.
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(41303, 1)"); err != nil {
		return Supplier{}, err
	}
	visibility, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		return Supplier{}, err
	}
	creating := id == ""
	var candidate Supplier
	if creating {
		active := "active"
		candidate.Status = &active
	} else {
		candidate, err = scanSupplier(tx.QueryRowContext(ctx, "SELECT "+supplierColumns+" FROM suppliers WHERE supplier_id = $1 FOR UPDATE", id))
		if err != nil {
			return Supplier{}, err
		}
		if revision != candidate.Revision {
			return Supplier{}, database.ErrStale
		}
	}
	fields := make([]string, 0, len(changes))
	for key := range changes {
		fields = append(fields, key)
	}
	slices.Sort(fields)
	targets := candidate.values()
	duplicateChanged := creating
	for _, key := range fields {
		target, ok := targets[key]
		if !ok {
			return Supplier{}, database.InvalidField(key)
		}
		if !visibility.Enabled(visibilityKey(key)) {
			return Supplier{}, database.HiddenField(key)
		}
		value, err := normalizeSupplierField(key, changes[key])
		if err != nil {
			return Supplier{}, err
		}
		*target = value
		switch key {
		case "company_name", "contact_person", "email_address", "phone_number", "alternative_phone_number":
			duplicateChanged = true
		}
	}
	if candidate.Name == nil && candidate.Company == nil {
		return Supplier{}, database.InvalidField("supplier_name")
	}
	if duplicateChanged && !confirmed {
		match, err := duplicateSupplier(ctx, tx, candidate)
		if err != nil {
			return Supplier{}, err
		}
		if match {
			return Supplier{}, ErrDuplicate
		}
	}
	args := []any{candidate.Name, candidate.Company, candidate.Contact, candidate.Phone,
		candidate.AlternativePhone, candidate.Email, candidate.Street, candidate.City, candidate.Status, candidate.Notes}
	query, action := `UPDATE suppliers SET supplier_name = $1, company_name = $2, contact_person = $3,
		phone_number = $4, alternative_phone_number = $5, email_address = $6, street_address = $7,
		city = $8, supplier_status = $9, notes = $10 WHERE supplier_id = $11`, "supplier_updated"
	if creating {
		query = "INSERT INTO suppliers (" + supplierDataColumns + ") VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)"
		action = "supplier_created"
	} else {
		args = append(args, candidate.ID)
	}
	saved, err := scanSupplier(tx.QueryRowContext(ctx, query+" RETURNING "+supplierColumns, args...))
	if err != nil {
		return Supplier{}, err
	}
	if err := database.Audit(ctx, tx, requestID, action, &actor, "supplier", &saved.ID, fields...); err != nil {
		return Supplier{}, err
	}
	return saved.visible(visibility), tx.Commit()
}
