package httpapi

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"herathsuperpos/backend/internal/alerts"
	"herathsuperpos/backend/internal/expenses"
)

type expenseAlertRoutes struct {
	expenses expenses.Service
	alerts   alerts.Service
}

func registerExpensesAndAlerts(mux *http.ServeMux, db *sql.DB, auth identityRoutes) {
	api := expenseAlertRoutes{expenses.New(db), alerts.New(db)}
	mux.HandleFunc("GET /api/v1/expenses", auth.protected(api.listExpenses))
	mux.HandleFunc("POST /api/v1/expenses", auth.protected(api.saveExpense))
	mux.HandleFunc("PATCH /api/v1/expenses/{id}", auth.protected(api.saveExpense))
	mux.HandleFunc("GET /api/v1/notification-settings", auth.protected(api.getPreferences))
	mux.HandleFunc("PUT /api/v1/notification-settings", auth.protected(api.savePreferences))
	mux.HandleFunc("GET /api/v1/notifications", auth.protected(api.inbox))
	mux.HandleFunc("POST /api/v1/notifications/{id}/read", auth.protected(api.markRead))
}

func (api expenseAlertRoutes) listExpenses(w http.ResponseWriter, r *http.Request, actor, _ string) error {
	q, limit, err := stockQuery(r.URL.RawQuery, []string{"expense_id"}, []string{"from", "to", "due_from", "due_to"},
		map[string][]string{"payment_status": {"paid", "unpaid"},
			"due_status": {"paid", "undated", "open", "due_soon", "due_today", "overdue", "upcoming"}})
	if err != nil || !dateRange(q, "from", "to") || !dateRange(q, "due_from", "due_to") {
		return errRequest
	}
	out, err := api.expenses.List(r.Context(), actor, expenses.Query{
		ID: q.Get("expense_id"), From: q.Get("from"), To: q.Get("to"), DueFrom: q.Get("due_from"), DueTo: q.Get("due_to"),
		Status: q.Get("payment_status"), DueState: q.Get("due_status"), Cursor: q.Get("cursor"), Limit: limit,
	}, time.Time{})
	if err == nil {
		writeJSON(w, http.StatusOK, out)
	}
	return err
}

func (api expenseAlertRoutes) saveExpense(w http.ResponseWriter, r *http.Request, actor, trace string) error {
	id := strings.ToLower(r.PathValue("id"))
	key, err := saleKey(r)
	if err != nil || id != "" && !idPattern.MatchString(id) {
		return errRequest
	}
	fields := expenses.Fields()
	allowed := fields
	if id != "" {
		allowed = append(allowed, "revision")
	}
	data, err := readJSON(w, r, 24*1024, allowed...)
	if err != nil {
		return err
	}
	var revision string
	if id != "" && (!required(data, "revision", &revision) || !revisionPattern.MatchString(revision)) {
		return errRequest
	}
	changes := make(map[string]*string, len(fields))
	for _, field := range fields {
		if raw := data[field]; raw != nil {
			var value *string
			if err := json.Unmarshal(raw, &value); err != nil {
				return errRequest
			}
			changes[field] = value
		}
	}
	if len(changes) == 0 {
		return errRequest
	}
	out, replay, err := api.expenses.Save(r.Context(), actor, trace, key, id, revision, changes)
	if err == nil {
		status := http.StatusOK
		if id == "" && !replay {
			status = http.StatusCreated
		}
		writeJSON(w, status, out)
	}
	return err
}

func (api expenseAlertRoutes) getPreferences(w http.ResponseWriter, r *http.Request, actor, _ string) error {
	out, err := api.alerts.Preferences(r.Context(), actor)
	if err == nil {
		writeJSON(w, http.StatusOK, out)
	}
	return err
}

func (api expenseAlertRoutes) savePreferences(w http.ResponseWriter, r *http.Request, actor, trace string) error {
	key, err := saleKey(r)
	if err != nil {
		return err
	}
	data, err := readJSON(w, r, 4096, append(alerts.Fields(), "revision")...)
	var revision string
	if err != nil || !required(data, "revision", &revision) || !revisionPattern.MatchString(revision) || len(data) < 2 {
		return errRequest
	}
	delete(data, "revision")
	out, err := api.alerts.SavePreferences(r.Context(), actor, trace, key, revision, data)
	if err == nil {
		writeJSON(w, http.StatusOK, out)
	}
	return err
}

func (api expenseAlertRoutes) inbox(w http.ResponseWriter, r *http.Request, actor, _ string) error {
	q, limit, err := stockQuery(r.URL.RawQuery, nil, nil, map[string][]string{"state": {"active", "unread", "resolved", "all"}})
	if err != nil {
		return err
	}
	state := q.Get("state")
	if state == "" {
		state = "active"
	}
	out, err := api.alerts.Inbox(r.Context(), actor, state, q.Get("cursor"), limit)
	if err == nil {
		writeJSON(w, http.StatusOK, out)
	}
	return err
}

func (api expenseAlertRoutes) markRead(w http.ResponseWriter, r *http.Request, actor, trace string) error {
	id := strings.ToLower(r.PathValue("id"))
	if !idPattern.MatchString(id) {
		return errRequest
	}
	if err := api.alerts.MarkRead(r.Context(), actor, trace, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
