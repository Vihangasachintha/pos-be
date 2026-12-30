//go:build integration

package httpapi_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"herathsuperpos/backend/internal/identity"
)

func TestReleaseAccessBoundaries(t *testing.T) {
	f := testIdentityWithSales(t, map[int64]string{})
	session := catalogueSession(t, f)
	if !session.Secure || !session.HttpOnly || session.SameSite != http.SameSiteStrictMode {
		t.Fatal("HTTPS session cookie is missing required attributes")
	}
	const object = "00000000-0000-4000-8000-000000000001"
	for _, target := range []struct{ method, route string }{
		{"PATCH", "/me"},
		{"PATCH", "/settings/fields"},
		{"POST", "/suppliers"},
		{"POST", "/products"},
		{"POST", "/stock-receipts"},
		{"POST", "/stock-adjustments"},
		{"POST", "/sales"},
		{"POST", "/sales/" + object + "/payments"},
		{"POST", "/sales/" + object + "/refunds"},
		{"POST", "/expenses"},
		{"PUT", "/notification-settings"},
	} {
		t.Run(target.method+target.route, func(t *testing.T) {
			body := map[string]string{"full_name": "Redacted fixture only"}
			f.request(t, target.method, target.route, testOrigin, nil, body, 401)
			f.request(t, target.method, target.route, "https://foreign.example.invalid", session, body, 403)
		})
	}
	for _, statement := range []string{
		"CREATE TABLE access_probe (id int)",
		"DELETE FROM audit_events WHERE false",
		"UPDATE sales SET grand_total = 9 WHERE false",
		"UPDATE stock_movements SET quantity_change = 9 WHERE false",
		"DELETE FROM refunds WHERE false",
	} {
		_, err := f.runtime.ExecContext(t.Context(), statement)
		var denied *pgconn.PgError
		if !errors.As(err, &denied) || denied.Code != "42501" {
			t.Fatalf("runtime privilege check failed for %q: %v", statement, err)
		}
	}
	var safe bool
	err := f.owner.QueryRow(`
		SELECT (SELECT count(*) FROM sales) + (SELECT count(*) FROM suppliers) +
			(SELECT count(*) FROM stock_movements) + (SELECT count(*) FROM expenses) = 0
	`).Scan(&safe)
	if err != nil || !safe {
		t.Fatalf("denied requests changed persisted business facts: %v", err)
	}
	denial := submitSale(t, f, session, "/api/v1/sales", identity.RequestID(), "https://foreign.example.invalid",
		map[string]string{"fixture": "redacted-fixture-only"})
	var body map[string]any
	if err := json.Unmarshal(denial.body, &body); err != nil || len(body) != 2 || strings.Contains(string(denial.body), "redacted-fixture-only") {
		t.Fatal("denial must contain only a stable code and request ID")
	}
}
