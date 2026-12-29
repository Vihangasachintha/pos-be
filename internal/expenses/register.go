package expenses

import (
	"context"
	"database/sql"
	"time"

	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/settings"
)

type Query struct {
	ID, From, To, DueFrom, DueTo, Status, DueState, Cursor string
	Limit                                                  int
}

type Summary struct {
	Total   *string `json:"total_expenses"`
	Count   *int    `json:"expense_entry_count"`
	DueSoon *int    `json:"due_soon_count"`
	Overdue *int    `json:"overdue_count"`
}

type Page struct {
	Items   []Expense `json:"items"`
	Summary Summary   `json:"summary"`
	AsOf    time.Time `json:"as_of"`
	Next    string    `json:"next_cursor,omitempty"`
}

const filtered = `WITH classified AS (
	SELECT e.*, expense_due_state(payment_status, due_date, ($1::timestamptz AT TIME ZONE 'Asia/Colombo')::date,
		coalesce((SELECT expense_warning_days FROM notification_settings WHERE admin_id=$2), 7)) AS due_state
	FROM expenses e
	WHERE (nullif($3,'') IS NULL OR expense_date >= nullif($3,'')::date)
		AND (nullif($4,'') IS NULL OR expense_date <= nullif($4,'')::date)
		AND (nullif($5,'') IS NULL OR due_date >= nullif($5,'')::date)
		AND (nullif($6,'') IS NULL OR due_date <= nullif($6,'')::date)
		AND ($7 = '' OR payment_status = $7)
		AND (nullif($8,'') IS NULL OR expense_id = nullif($8,'')::uuid)
), filtered AS (
	SELECT * FROM classified WHERE $9 = '' OR due_state = $9 OR ($9 = 'upcoming' AND due_state IN ('due_soon','due_today'))
) `

func (s Service) List(ctx context.Context, actor string, q Query, at time.Time) (Page, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return Page{}, err
	}
	defer tx.Rollback()
	v, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		return Page{}, err
	}
	out, err := ListSnapshot(ctx, tx, v, actor, q, at, false)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

// ListSnapshot shares the register?s dated and deadline scopes with reporting.
func ListSnapshot(ctx context.Context, tx *sql.Tx, v settings.Visibility, actor string, q Query, at time.Time, reporting bool) (Page, error) {
	for _, filter := range []struct{ key, from, to string }{
		{"expense_date", q.From, q.To}, {"due_date", q.DueFrom, q.DueTo},
		{"expense_payment_status", q.Status, ""}, {"due_status", q.DueState, ""},
	} {
		if (filter.from != "" || filter.to != "") && !v.Enabled(filter.key) && !reporting {
			return Page{}, database.HiddenField(filter.key)
		}
	}
	if at.IsZero() {
		if err := tx.QueryRowContext(ctx, "SELECT transaction_timestamp()").Scan(&at); err != nil {
			return Page{}, err
		}
	}
	out := Page{Items: []Expense{}, AsOf: at.UTC()}
	args := []any{at, actor, q.From, q.To, q.DueFrom, q.DueTo, q.Status, q.ID, q.DueState}
	err := tx.QueryRowContext(ctx, filtered+`SELECT coalesce(sum(expense_amount),0.00)::text, count(*),
		count(*) FILTER (WHERE due_state IN ('due_soon','due_today')), count(*) FILTER (WHERE due_state='overdue')
		FROM filtered`, args...).Scan(&out.Summary.Total, &out.Summary.Count, &out.Summary.DueSoon, &out.Summary.Overdue)
	if err != nil {
		return Page{}, err
	}
	if !reporting && !v.Enabled("total_expenses") {
		out.Summary.Total = nil
	}
	if !reporting && !v.Enabled("expense_entry_count") {
		out.Summary.Count = nil
	}
	if !reporting && !v.Enabled("due_status") {
		out.Summary.DueSoon, out.Summary.Overdue = nil, nil
	}
	if q.Limit == 0 {
		return out, nil
	}
	sortDate, direction, comparison := "expense_date", "DESC", "<"
	if q.DueState == "upcoming" {
		sortDate, direction, comparison = "due_date", "ASC", ">"
	}
	rows, err := tx.QueryContext(ctx, filtered+"SELECT "+columns+`, due_state FROM filtered
        WHERE (nullif($10,'') IS NULL OR (`+sortDate+`, expense_id) `+comparison+`
            (SELECT `+sortDate+`, expense_id FROM expenses WHERE expense_id=nullif($10,'')::uuid))
        ORDER BY `+sortDate+" "+direction+", expense_id "+direction+" LIMIT $11", append(args, q.Cursor, q.Limit+1)...)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	for rows.Next() {
		x, err := read(rows, true)
		if err != nil {
			return Page{}, err
		}
		out.Items = append(out.Items, visible(x, v))
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	if len(out.Items) > q.Limit {
		out.Next = out.Items[q.Limit-1].ID
		out.Items = out.Items[:q.Limit]
	}
	return out, nil
}
