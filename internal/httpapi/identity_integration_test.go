//go:build integration

package httpapi_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/httpapi"
	"herathsuperpos/backend/internal/identity"
	"herathsuperpos/backend/migrations"
)

const testOrigin = "https://superpos.example.invalid"

type identityFixture struct {
	owner   *sql.DB
	runtime *sql.DB
	server  *httptest.Server
}

func testIdentity(t *testing.T) identityFixture {
	return testIdentityWithSales(t, nil)
}

func testIdentityWithSales(t *testing.T, legacy map[int64]string) identityFixture {
	t.Helper()
	config, err := pgx.ParseConfig(os.Getenv("SUPERPOS_TEST_DATABASE_URL"))
	if err != nil || config.Database != "superpos_test" {
		t.Fatal("SUPERPOS_TEST_DATABASE_URL must identify the isolated superpos_test database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var random [8]byte
	rand.Read(random[:])
	schema := "m02_" + hex.EncodeToString(random[:])
	admin := stdlib.OpenDB(*config)
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Errorf("remove isolated identity schema: %v", err)
		}
		admin.Close()
	})
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema+"; GRANT USAGE ON SCHEMA "+schema+" TO superpos_app"); err != nil {
		t.Fatal(err)
	}

	config.RuntimeParams["search_path"] = schema
	owner := stdlib.OpenDB(*config)
	t.Cleanup(func() { owner.Close() })
	applied, err := database.Migrate(ctx, owner, migrations.Files)
	if err != nil || len(applied) != 11 {
		t.Fatalf("fresh migration: applied %d versions, error %v", len(applied), err)
	}

	runtime := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE superpos_app")
		return err
	}))
	t.Cleanup(func() { runtime.Close() })
	var handler http.Handler
	if legacy == nil {
		handler = httpapi.NewWithCatalogueImages(runtime, identity.New(runtime, time.Hour), testOrigin, t.TempDir())
	} else {
		handler = httpapi.NewWithSales(runtime, identity.New(runtime, time.Hour), testOrigin, t.TempDir(), legacy)
	}
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	return identityFixture{owner: owner, runtime: runtime, server: server}
}

type result struct {
	Profile identity.Profile
	Cookie  *http.Cookie
	Code    string
	ID      string
}

func (f identityFixture) request(t *testing.T, method, path, origin string, cookie *http.Cookie, body any, want int) result {
	t.Helper()
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequestWithContext(t.Context(), method, f.server.URL+"/api/v1"+path, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		t.Fatalf("%s %s: got HTTP %d, want %d (request %s)", method, path, resp.StatusCode, want, resp.Header.Get("X-Request-ID"))
	}

	var saved result
	if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("X-Request-ID") == "" ||
		resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("identity response headers violate cache, origin or tracing requirements")
	}
	if len(resp.Cookies()) > 0 {
		saved.Cookie = resp.Cookies()[0]
	}
	if want == http.StatusNoContent {
		return saved
	}
	if want < 400 {
		var fields map[string]json.RawMessage
		if err := json.NewDecoder(resp.Body).Decode(&fields); err != nil || len(fields) != 9 {
			t.Fatal("identity response must contain exactly the nine safe profile fields")
		}
		for _, field := range []string{"admin_id", "full_name", "username", "email_address", "phone_number",
			"preferred_language", "account_status", "last_login_at", "session_expires_at"} {
			if _, exists := fields[field]; !exists {
				t.Fatalf("profile field %s is missing", field)
			}
		}
		profile, err := json.Marshal(fields)
		if err != nil || json.Unmarshal(profile, &saved.Profile) != nil {
			t.Fatal("could not decode safe profile")
		}
	} else {
		var denial struct {
			Code      string `json:"code"`
			RequestID string `json:"request_id"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&denial); err != nil || denial.Code == "" ||
			denial.RequestID != resp.Header.Get("X-Request-ID") {
			t.Fatal("error must have a stable code and matching request ID")
		}
		saved.Code, saved.ID = denial.Code, denial.RequestID
	}
	return saved
}

func (f identityFixture) login(t *testing.T, username, password string, previous *http.Cookie) result {
	t.Helper()
	res := f.request(t, "POST", "/sessions", testOrigin, previous, identity.SignIn{Username: username, Password: password}, 201)
	if res.Cookie == nil || res.Cookie.Name != "__Host-superpos_session" || !res.Cookie.HttpOnly ||
		!res.Cookie.Secure || res.Cookie.SameSite != http.SameSiteStrictMode || res.Cookie.Path != "/" ||
		res.Cookie.Domain != "" || res.Cookie.Value == "" || res.Profile.LastLogin == nil ||
		!res.Profile.SessionExpiresAt.After(time.Now()) {
		t.Fatal("secure session cookie or profile timestamps are missing")
	}
	return res
}

func TestIdentityLifecycle(t *testing.T) {
	f := testIdentity(t)
	ctx := t.Context()
	secret := rand.Text()
	newSecret := rand.Text()

	if err := identity.AddAdmin(ctx, f.owner, "  Owner.Example  ", "Example Administrator", secret, true); err != nil {
		t.Fatal("bootstrap failed")
	}
	if err := identity.AddAdmin(ctx, f.owner, "second", "Example Second", secret, true); !errors.Is(err, identity.ErrBootstrapped) {
		t.Fatal("bootstrap must work only once")
	}
	if err := identity.AddAdmin(ctx, f.owner, " OWNER.EXAMPLE ", "Duplicate", secret, false); !errors.Is(err, identity.ErrUsernameUsed) {
		t.Fatal("normalized duplicate username must be rejected")
	}
	if err := identity.SetAccountStatus(ctx, f.owner, "owner.example", "disabled"); !errors.Is(err, identity.ErrLastActive) {
		t.Fatal("must protect the last active administrator")
	}

	t.Run("anonymous and origin denials", func(t *testing.T) {
		for _, operation := range []struct{ method, path string }{
			{"GET", "/me"}, {"PATCH", "/me"}, {"DELETE", "/sessions/current"},
		} {
			var body any
			if operation.method == "PATCH" {
				body = map[string]string{"preferred_language": "ta"}
			}
			f.request(t, operation.method, operation.path, testOrigin, nil, body, 401)
		}
		for _, origin := range []string{"", "null", "https://other.example.invalid"} {
			f.request(t, "POST", "/sessions", origin, nil, identity.SignIn{Username: "owner.example", Password: secret}, 403)
		}
	})

	t.Run("localized sign-in and revoked replay", func(t *testing.T) {
		current := f.login(t, "OWNER.EXAMPLE", secret, nil)
		if current.Profile.Username != "owner.example" || current.Profile.Language != "en" {
			t.Fatal("username normalization or initial language did not persist")
		}
		for _, language := range []string{"si", "ta", "en"} {
			profile := f.request(t, "PATCH", "/me", testOrigin, current.Cookie, map[string]string{"preferred_language": language}, 200)
			if profile.Profile.Language != language {
				t.Fatal("preferred language was not saved")
			}
			out := f.request(t, "DELETE", "/sessions/current", testOrigin, current.Cookie, nil, 204)
			if out.Cookie == nil || out.Cookie.MaxAge >= 0 {
				t.Fatal("sign-out did not expire the browser cookie")
			}
			denial := f.request(t, "GET", "/me", "", current.Cookie, nil, 401)
			if denial.Code != "authentication_required" {
				t.Fatal("replayed cookie was not denied")
			}
			current = f.login(t, "owner.example", secret, nil)
			if current.Profile.Language != language {
				t.Fatal("preferred language did not survive a new sign-in")
			}
		}
		rotated := f.login(t, "owner.example", secret, current.Cookie)
		if rotated.Cookie.Value == current.Cookie.Value {
			t.Fatal("sign-in must rotate the previous token")
		}
		f.request(t, "GET", "/me", "", current.Cookie, nil, 401)
		f.request(t, "GET", "/me", "https://other.example.invalid", rotated.Cookie, nil, 403)
		f.request(t, "PATCH", "/me", "https://other.example.invalid", rotated.Cookie, map[string]string{"full_name": "Changed"}, 403)
		f.request(t, "DELETE", "/sessions/current", "", rotated.Cookie, nil, 403)
		f.request(t, "PATCH", "/me", testOrigin, rotated.Cookie, map[string]string{"admin_id": current.Profile.AdminID}, 400)
		f.request(t, "PATCH", "/me", testOrigin, rotated.Cookie, map[string]string{"preferred_language": "fr"}, 422)

		var hasRawToken, hasDigest bool
		if err := f.owner.QueryRow(`SELECT EXISTS (SELECT 1 FROM admin_sessions WHERE session_token_hash = $1),
			EXISTS (SELECT 1 FROM admin_sessions WHERE session_token_hash ~ '^[0-9a-f]{64}$')`, rotated.Cookie.Value).Scan(&hasRawToken, &hasDigest); err != nil ||
			hasRawToken || !hasDigest {
			t.Fatal("session storage must contain a digest and no raw cookie")
		}
		if _, err := f.owner.Exec(`UPDATE admin_sessions SET signed_in_at = now() - interval '2 hours',
			session_expires_at = now() - interval '1 hour' WHERE signed_out_at IS NULL AND revoked_at IS NULL`); err != nil {
			t.Fatal("could not set up the expired-session case")
		}
		f.request(t, "GET", "/me", "", rotated.Cookie, nil, 401)
	})

	t.Run("contact reauthentication and password rotation", func(t *testing.T) {
		a := f.login(t, "owner.example", secret, nil)
		b := f.login(t, "owner.example", secret, nil)
		patch := map[string]string{"phone_number": "0710000000", "email_address": "ops@example.invalid"}
		denial := f.request(t, "PATCH", "/me", testOrigin, a.Cookie, patch, 403)
		if denial.Code != "reauthentication_required" {
			t.Fatal("contact details must require reauthentication")
		}
		patch["current_password"] = "synthetic incorrect password"
		f.request(t, "PATCH", "/me", testOrigin, a.Cookie, patch, 403)
		patch["current_password"] = secret
		saved := f.request(t, "PATCH", "/me", testOrigin, a.Cookie, patch, 200)
		if saved.Profile.PhoneNumber == nil || *saved.Profile.PhoneNumber != "0710000000" ||
			saved.Profile.EmailAddress == nil || *saved.Profile.EmailAddress != "ops@example.invalid" {
			t.Fatal("contact details did not persist as text")
		}
		cleared := f.request(t, "PATCH", "/me", testOrigin, a.Cookie, map[string]string{
			"current_password": secret, "email_address": "",
		}, 200)
		if cleared.Profile.EmailAddress != nil || cleared.Profile.PhoneNumber == nil {
			t.Fatal("clearing a contact value changed an omitted field")
		}
		changed := f.request(t, "PATCH", "/me", testOrigin, a.Cookie, map[string]string{
			"current_password": secret, "new_password": newSecret,
		}, 200)
		if changed.Cookie == nil || changed.Cookie.Value == a.Cookie.Value {
			t.Fatal("password change must issue a replacement cookie")
		}
		f.request(t, "GET", "/me", "", a.Cookie, nil, 401)
		f.request(t, "GET", "/me", "", b.Cookie, nil, 401)
		f.request(t, "GET", "/me", "", changed.Cookie, nil, 200)
		denial = f.request(t, "POST", "/sessions", testOrigin, nil, identity.SignIn{Username: "owner.example", Password: secret}, 401)
		if denial.Code != "invalid_credentials" {
			t.Fatal("old password must be denied")
		}
		f.login(t, "owner.example", newSecret, nil)
	})

	t.Run("disabled and locked accounts", func(t *testing.T) {
		if err := identity.AddAdmin(ctx, f.owner, "second", "Example Second", secret, false); err != nil {
			t.Fatal("could not add second named administrator")
		}
		second := f.login(t, "second", secret, nil)
		for _, status := range []string{"locked", "disabled"} {
			if err := identity.SetAccountStatus(ctx, f.owner, "second", status); err != nil {
				t.Fatal("could not change administrator status")
			}
			denied := f.request(t, "POST", "/sessions", testOrigin, nil, identity.SignIn{Username: "second", Password: secret}, 401)
			unknown := f.request(t, "POST", "/sessions", testOrigin, nil, identity.SignIn{Username: "missing", Password: secret}, 401)
			if denied.Code != unknown.Code || denied.Code != "invalid_credentials" {
				t.Fatal("locked, disabled and unknown accounts require indistinguishable login errors")
			}
			f.request(t, "GET", "/me", "", second.Cookie, nil, 401)
		}

		if err := identity.SetAccountStatus(ctx, f.owner, "second", "active"); err != nil {
			t.Fatal("could not re-enable second administrator")
		}
		f.request(t, "GET", "/me", "", second.Cookie, nil, 401)
	})

	t.Run("concurrent last-active protection", func(t *testing.T) {
		results := make(chan error, 2)
		for _, name := range []string{"owner.example", "second"} {
			go func(username string) { results <- identity.SetAccountStatus(ctx, f.owner, username, "disabled") }(name)
		}
		outcomes := map[error]int{<-results: 1}
		outcomes[<-results]++
		if outcomes[nil] != 1 || outcomes[identity.ErrLastActive] != 1 {
			t.Fatal("concurrent status changes must preserve one active administrator")
		}
	})

	t.Run("throttling and restricted redacted audit", func(t *testing.T) {
		for attempt := 0; attempt < 11; attempt++ {
			want := 401
			if attempt == 10 {
				want = 429
			}
			f.request(t, "POST", "/sessions", testOrigin, nil, identity.SignIn{Username: "throttle", Password: "incorrect"}, want)
		}
		for _, query := range []string{
			"SELECT action FROM audit_events", "UPDATE audit_events SET action = 'changed'", "DELETE FROM audit_events",
			"UPDATE admin_accounts SET account_status = 'disabled'", "DELETE FROM admin_sessions",
		} {
			_, err := f.runtime.Exec(query)
			var dbErr *pgconn.PgError
			if !errors.As(err, &dbErr) || dbErr.Code != "42501" {
				t.Fatal("runtime role must be denied administrative and audit mutation privileges")
			}
		}
		rows, err := f.owner.Query("SELECT action, changes::text FROM audit_events")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		seen := map[string]bool{}
		var languageAudit bool
		for rows.Next() {
			var action, changes string
			if err := rows.Scan(&action, &changes); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(changes, secret) || strings.Contains(changes, newSecret) ||
				strings.Contains(changes, "example.invalid") || strings.Contains(changes, "0710000000") {
				t.Fatal("audit contains secret or contact values")
			}
			seen[action] = true
			languageAudit = languageAudit || action == "profile_updated" && strings.Contains(changes, "\"preferred_language\"")
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if !languageAudit {
			t.Fatal("audit must identify a preference edit without recording its value")
		}
		for _, action := range []string{"admin_bootstrapped", "admin_added", "sign_in_denied", "sign_in_throttled",
			"origin_denied", "sign_in", "profile_updated", "password_changed", "session_denied", "sign_out"} {
			if !seen[action] {
				t.Errorf("missing audit action %s", action)
			}
		}
	})
}
