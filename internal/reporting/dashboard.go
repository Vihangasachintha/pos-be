package reporting

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/expenses"
	"herathsuperpos/backend/internal/inventory"
	"herathsuperpos/backend/internal/sales"
	"herathsuperpos/backend/internal/settings"
)

const previewLimit = 5

type Panel[T any] struct {
	Data  *T     `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

type Sales struct {
	Revenue      json.RawMessage   `json:"daily_revenue,omitempty"`
	Transactions json.RawMessage   `json:"daily_transactions,omitempty"`
	Recent       []json.RawMessage `json:"recent_sales"`
}

type Catalogue struct {
	Products   *int `json:"total_products,omitempty"`
	Categories *int `json:"total_categories,omitempty"`
	Suppliers  *int `json:"total_suppliers,omitempty"`
}

type Expenses struct {
	Daily    *string      `json:"daily_expenses,omitempty"`
	DueSoon  *int         `json:"expenses_due_soon,omitempty"`
	Overdue  *int         `json:"overdue_expenses,omitempty"`
	Upcoming []ExpenseRow `json:"upcoming_expenses"`
}

type ExpenseRow struct {
	ID          string  `json:"id"`
	Description *string `json:"expense_description,omitempty"`
	Amount      *string `json:"expense_amount,omitempty"`
	DueDate     *string `json:"due_date,omitempty"`
	DueState    *string `json:"due_status,omitempty"`
}

type Dashboard struct {
	AsOf        time.Time                     `json:"as_of"`
	BusinessDay string                        `json:"business_day"`
	RequestID   string                        `json:"request_id"`
	Sales       *Panel[Sales]                 `json:"sales,omitempty"`
	Catalogue   *Panel[Catalogue]             `json:"catalogue,omitempty"`
	Stock       *Panel[inventory.StockReport] `json:"stock,omitempty"`
	Expenses    *Panel[Expenses]              `json:"expenses,omitempty"`
}

func Read(ctx context.Context, db *sql.DB, actor, trace, only string) (Dashboard, error) {
	out := Dashboard{RequestID: trace}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, `SELECT transaction_timestamp(),
        (transaction_timestamp() AT TIME ZONE 'Asia/Colombo')::date::text`).Scan(&out.AsOf, &out.BusinessDay); err != nil {
		return out, err
	}
	out.AsOf = out.AsOf.UTC()
	v, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		return out, err
	}
	if only == "" || only == "sales" {
		out.Sales, err = readPanel(ctx, tx, trace, "sales", func() (Sales, error) {
			return salesPanel(ctx, tx, v, out.BusinessDay)
		})
		if err != nil {
			return out, err
		}
	}
	if only == "" || only == "catalogue" {
		out.Catalogue, err = readPanel(ctx, tx, trace, "catalogue", func() (Catalogue, error) {
			return cataloguePanel(ctx, tx, v)
		})
		if err != nil {
			return out, err
		}
	}
	if only == "" || only == "stock" {
		out.Stock, err = readPanel(ctx, tx, trace, "stock", func() (inventory.StockReport, error) {
			return inventory.StockSnapshot(ctx, tx, v, actor, previewLimit)
		})
		if err != nil {
			return out, err
		}
	}
	if only == "" || only == "expenses" {
		out.Expenses, err = readPanel(ctx, tx, trace, "expenses", func() (Expenses, error) {
			return expensesPanel(ctx, tx, v, actor, out.BusinessDay, out.AsOf)
		})
		if err != nil {
			return out, err
		}
	}
	return out, tx.Commit()
}

// A savepoint isolates a query failure without losing the snapshot shared by the other panels.
func readPanel[T any](ctx context.Context, tx *sql.Tx, trace, name string, read func() (T, error)) (*Panel[T], error) {
	if _, err := tx.ExecContext(ctx, "SAVEPOINT dashboard_panel"); err != nil {
		return nil, err
	}
	data, err := read()
	out := &Panel[T]{Data: &data}
	if err != nil {
		if _, rollback := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT dashboard_panel"); rollback != nil {
			return nil, fmt.Errorf("restore dashboard snapshot: %w", rollback)
		}
		slog.Warn("dashboard panel unavailable", "panel", name, "request_id", trace)
		out = &Panel[T]{Error: "unavailable"}
	}
	_, err = tx.ExecContext(ctx, "RELEASE SAVEPOINT dashboard_panel")
	return out, err
}

func salesPanel(ctx context.Context, tx *sql.Tx, v settings.Visibility, day string) (Sales, error) {
	out := Sales{Recent: []json.RawMessage{}}
	page, err := sales.HistorySnapshot(ctx, tx, v, sales.HistoryQuery{Limit: previewLimit}, day)
	if err != nil {
		return out, err
	}
	if v.Enabled("daily_revenue") {
		out.Revenue = page.Summary["net_sales"]
	}
	if v.Enabled("daily_transactions") {
		out.Transactions = page.Summary["total_transactions"]
	}
	for _, row := range page.Items {
		selected := map[string]json.RawMessage{}
		for _, key := range []string{"id", "invoice_number", "transaction_date", "transaction_time", "grand_total", "payment_method"} {
			if value, ok := row[key]; ok {
				selected[key] = value
			}
		}
		raw, err := json.Marshal(selected)
		if err != nil {
			return out, err
		}
		out.Recent = append(out.Recent, raw)
	}
	return out, nil
}

func cataloguePanel(ctx context.Context, tx *sql.Tx, v settings.Visibility) (Catalogue, error) {
	var out Catalogue
	for _, item := range []struct {
		key   string
		field **int
		count func(context.Context, *sql.Tx) (int, error)
	}{
		{"total_products", &out.Products, catalogue.ProductCount},
		{"total_categories", &out.Categories, catalogue.CategoryCount},
		{"total_suppliers", &out.Suppliers, catalogue.ActiveSupplierCount},
	} {
		if v.Enabled(item.key) {
			count, err := item.count(ctx, tx)
			if err != nil {
				return out, err
			}
			*item.field = &count
		}
	}
	return out, nil
}

func expensesPanel(ctx context.Context, tx *sql.Tx, v settings.Visibility, actor, day string, at time.Time) (Expenses, error) {
	out := Expenses{Upcoming: []ExpenseRow{}}
	if v.Enabled("daily_expenses") {
		daily, err := expenses.ListSnapshot(ctx, tx, v, actor, expenses.Query{From: day, To: day}, at, true)
		if err != nil {
			return out, err
		}
		out.Daily = daily.Summary.Total
	}
	deadlines, err := expenses.ListSnapshot(ctx, tx, v, actor, expenses.Query{}, at, true)
	if err != nil {
		return out, err
	}
	if v.Enabled("expenses_due_soon") {
		out.DueSoon = deadlines.Summary.DueSoon
	}
	if v.Enabled("overdue_expenses") {
		out.Overdue = deadlines.Summary.Overdue
	}
	upcoming, err := expenses.ListSnapshot(ctx, tx, v, actor, expenses.Query{DueState: "upcoming", Limit: previewLimit}, at, true)
	if err != nil {
		return out, err
	}
	for _, row := range upcoming.Items {
		out.Upcoming = append(out.Upcoming, ExpenseRow{row.ID, row.Description, row.Amount, row.Due, row.DueState})
	}
	return out, nil
}
