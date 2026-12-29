package expenses

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/settings"
)

type Service struct{ db *sql.DB }

func New(db *sql.DB) Service { return Service{db} }

type Expense struct {
	ID          string     `json:"expense_id"`
	Date        *string    `json:"expense_date"`
	Description *string    `json:"expense_description"`
	Amount      *string    `json:"expense_amount"`
	Due         *string    `json:"due_date"`
	Status      *string    `json:"payment_status"`
	PaidAt      *time.Time `json:"paid_at"`
	Notes       *string    `json:"notes"`
	DueState    *string    `json:"due_status"`
	Revision    string     `json:"revision"`
}

const columns = "expense_id, expense_date::text, expense_description, expense_amount::text, due_date::text, payment_status, paid_at, notes"

func read(row interface{ Scan(...any) error }, state bool) (Expense, error) {
	var x Expense
	fields := []any{&x.ID, &x.Date, &x.Description, &x.Amount, &x.Due, &x.Status, &x.PaidAt, &x.Notes}
	if state {
		fields = append(fields, &x.DueState)
	}
	if err := row.Scan(fields...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = database.ErrNotFound
		}
		return Expense{}, err
	}
	if x.PaidAt != nil {
		utc := x.PaidAt.UTC()
		x.PaidAt = &utc
	}
	snapshot := x
	snapshot.DueState = nil
	var err error
	x.Revision, err = database.Revision(snapshot)
	return x, err
}

func visible(x Expense, v settings.Visibility) Expense {
	for key, field := range map[string]**string{
		"expense_date": &x.Date, "expense_description": &x.Description, "expense_amount": &x.Amount,
		"due_date": &x.Due, "expense_payment_status": &x.Status, "expense_notes": &x.Notes, "due_status": &x.DueState,
	} {
		if !v.Enabled(key) {
			*field = nil
		}
	}
	if !v.Enabled("paid_at") {
		x.PaidAt = nil
	}
	// The ID remains an opaque resource handle for authorized links and edits.
	return x
}

var changeFields = []string{"expense_date", "expense_description", "expense_amount", "due_date", "payment_status", "paid_at", "notes"}

func Fields() []string { return append([]string(nil), changeFields...) }

func visibilityKey(key string) string {
	switch key {
	case "payment_status":
		return "expense_payment_status"
	case "notes":
		return "expense_notes"
	default:
		return key
	}
}

var money = regexp.MustCompile(`^(0|[1-9][0-9]{0,15})(\.[0-9]{1,2})?$`)
var timestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,6})?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

func validDate(value string) bool {
	date, err := time.Parse(time.DateOnly, value)
	return err == nil && date.Year() > 0
}

func apply(x Expense, changes map[string]*string, v settings.Visibility) (Expense, error) {
	stringFields := map[string]**string{
		"expense_date": &x.Date, "expense_description": &x.Description, "expense_amount": &x.Amount,
		"due_date": &x.Due, "payment_status": &x.Status, "notes": &x.Notes,
	}
	for _, key := range changeFields {
		value, changed := changes[key]
		if !changed {
			continue
		}
		if !v.Enabled(visibilityKey(key)) {
			return Expense{}, database.HiddenField(visibilityKey(key))
		}
		if key == "paid_at" {
			x.PaidAt = nil
			if value != nil {
				at, err := time.Parse(time.RFC3339Nano, *value)
				if err != nil || !timestamp.MatchString(*value) || at.UTC().Year() < 1 || at.UTC().Year() > 9999 {
					return Expense{}, database.InvalidField(key)
				}
				at = at.UTC()
				x.PaidAt = &at
			}
			continue
		}
		if value != nil && (key == "expense_description" || key == "notes") {
			clean := strings.TrimSpace(*value)
			value = &clean
			if key == "notes" && clean == "" {
				value = nil
			}
		}
		*stringFields[key] = value
	}
	for _, key := range []string{"expense_date", "expense_description", "expense_amount"} {
		if *stringFields[key] == nil && !v.Enabled(key) {
			return Expense{}, database.HiddenField(key)
		}
	}
	switch {
	case x.Date == nil || !validDate(*x.Date):
		return Expense{}, database.InvalidField("expense_date")
	case x.Description == nil || *x.Description == "" || utf8.RuneCountInString(*x.Description) > 240 ||
		strings.ContainsFunc(*x.Description, unicode.IsControl):
		return Expense{}, database.InvalidField("expense_description")
	case x.Amount == nil || !money.MatchString(*x.Amount) || strings.Trim(*x.Amount, "0.") == "":
		return Expense{}, database.InvalidField("expense_amount")
	case x.Due != nil && !validDate(*x.Due):
		return Expense{}, database.InvalidField("due_date")
	case x.Status == nil || *x.Status != "paid" && *x.Status != "unpaid":
		return Expense{}, database.InvalidField("expense_payment_status")
	case (*x.Status == "paid") != (x.PaidAt != nil):
		if !v.Enabled("paid_at") {
			return Expense{}, database.HiddenField("paid_at")
		}
		return Expense{}, database.InvalidField("paid_at")
	case x.Notes != nil && (utf8.RuneCountInString(*x.Notes) > 2000 || strings.ContainsRune(*x.Notes, 0)):
		return Expense{}, database.InvalidField("expense_notes")
	}
	return x, nil
}

func (s Service) Save(ctx context.Context, actor, trace, key, id, revision string, changes map[string]*string) (Expense, bool, error) {
	operation := "create_expense"
	if id != "" {
		operation = "edit_expense"
	}
	input := struct {
		ID, Revision string
		Changes      map[string]*string
	}{id, revision, changes}
	var visibility settings.Visibility
	out, replay, err := database.RunCommand(ctx, s.db, operation, actor, key, input, func(tx *sql.Tx, claim string) (Expense, string, error) {
		if err := settings.LockConfiguration(ctx, tx, false); err != nil {
			return Expense{}, "", err
		}
		v, err := settings.ReadVisibility(ctx, tx)
		if err != nil {
			return Expense{}, "", err
		}
		visibility = v
		unpaid := "unpaid"
		x := Expense{ID: claim, Status: &unpaid}
		if id != "" {
			x, err = read(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM expenses WHERE expense_id=$1 FOR NO KEY UPDATE", id), false)
			if err != nil {
				return Expense{}, "", err
			}
			if x.Revision != revision {
				return Expense{}, "", database.ErrStale
			}
		}
		x, err = apply(x, changes, v)
		if err != nil {
			return Expense{}, "", err
		}
		query := `INSERT INTO expenses (expense_id, expense_date, expense_description, expense_amount, due_date, payment_status, paid_at, notes)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`
		if id != "" {
			query = `UPDATE expenses SET expense_date=$2, expense_description=$3, expense_amount=$4,
				due_date=$5, payment_status=$6, paid_at=$7, notes=$8 WHERE expense_id=$1`
		}
		x, err = read(tx.QueryRowContext(ctx, query+" RETURNING "+columns+`,
			expense_due_state(payment_status, due_date, (transaction_timestamp() AT TIME ZONE 'Asia/Colombo')::date,
				coalesce((SELECT expense_warning_days FROM notification_settings WHERE admin_id=$9), 7))`,
			x.ID, x.Date, x.Description, x.Amount, x.Due, x.Status, x.PaidAt, x.Notes, actor), true)
		if err != nil {
			return Expense{}, "", err
		}
		var changed []string
		for _, field := range changeFields {
			if _, ok := changes[field]; ok {
				changed = append(changed, visibilityKey(field))
			}
		}
		return x, x.ID, database.Audit(ctx, tx, trace, operation, &actor, "expense", &x.ID, changed...)
	})
	if err == nil && replay {
		visibility, err = settings.ReadVisibility(ctx, s.db)
	}
	return visible(out, visibility), replay, err
}
