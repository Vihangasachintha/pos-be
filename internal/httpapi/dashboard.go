package httpapi

import (
	"database/sql"
	"net/http"
	"net/url"
	"slices"

	"herathsuperpos/backend/internal/reporting"
)

func registerDashboard(mux *http.ServeMux, db *sql.DB, auth identityRoutes) {
	mux.HandleFunc("GET /api/v1/dashboard", auth.protected(func(w http.ResponseWriter, r *http.Request, actor, trace string) error {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query) > 1 {
			return errRequest
		}
		panel := query.Get("panel")
		if len(query) != 0 && (len(query["panel"]) != 1 || !slices.Contains(
			[]string{"sales", "catalogue", "stock", "expenses"}, panel)) {
			return errRequest
		}
		out, err := reporting.Read(r.Context(), db, actor, trace, panel)
		if err == nil {
			writeJSON(w, http.StatusOK, out)
		}
		return err
	}))
}
