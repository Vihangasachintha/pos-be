//go:build integration

package httpapi_test

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	reference "herathsuperpos/backend/docs/superpos"
	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/identity"
	"herathsuperpos/backend/internal/settings"
	"herathsuperpos/backend/migrations"
)

func adminRequest(t *testing.T, f identityFixture, cookie *http.Cookie, method, path string, body any, want int, out any) string {
	t.Helper()
	payload, err := json.Marshal(body)
	if raw, ok := body.(json.RawMessage); ok {
		payload, err = raw, nil
	}
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, f.server.URL+"/api/v1"+path, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", testOrigin)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != want || resp.Header.Get("X-Request-ID") == "" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("%s %s: HTTP %d, want %d (request %s)", method, path, resp.StatusCode, want, resp.Header.Get("X-Request-ID"))
	}
	if want >= 400 {
		var failure struct {
			Code      string
			RequestID string `json:"request_id"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&failure); err != nil || failure.RequestID != resp.Header.Get("X-Request-ID") {
			t.Fatal("missing request ID on API error")
		}
		return failure.Code
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	return ""
}

func TestAdministrationSettings(t *testing.T) {
	f := testIdentity(t)
	password := rand.Text()
	if err := identity.AddAdmin(t.Context(), f.owner, "settings.demo", "Synthetic Admin", password, true); err != nil {
		t.Fatal(err)
	}
	a := f.login(t, "settings.demo", password, nil).Cookie
	b := f.login(t, "settings.demo", password, nil).Cookie
	request := func(cookie *http.Cookie, method, path string, body any, status int, out any) string {
		t.Helper()
		return adminRequest(t, f, cookie, method, path, body, status, out)
	}
	const fields, langs = "/settings/fields", "/settings/languages"
	request(nil, "GET", fields, nil, 401, nil)
	request(nil, "PATCH", langs, map[string]any{}, 401, nil)
	var baseline settings.Fields
	request(a, "GET", fields, nil, 200, &baseline)

	var workbook struct {
		Controls   []struct{ Key, Label, Group string } `json:"Admin controls"`
		Placements []settings.Placement                 `json:"Page fields"`
		Hash       string                               `json:"sha256"`
	}
	if err := json.Unmarshal([]byte(reference.Fields), &workbook); err != nil {
		t.Fatal(err)
	}
	if len(baseline.Fields) != 170 || len(baseline.Placements) != 310 ||
		baseline.Version != "v1:"+workbook.Hash || !bytes.Equal(mustJSON(t, baseline.Placements), mustJSON(t, workbook.Placements)) {
		t.Fatal("T18: registry does not match the 170 controls and 310 workbook placements")
	}
	for i, field := range baseline.Fields {
		source := workbook.Controls[i]
		if field.Key != source.Key || field.English != source.Label || field.Group != source.Group ||
			field.Sinhala == "" || field.Tamil == "" || !field.Enabled {
			t.Fatalf("T18: invalid initial switch %q", field.Key)
		}
	}
	change := func(key string, enabled bool) map[string]any { return map[string]any{"key": key, "enabled": enabled} }
	patch := func(revision string, changes ...map[string]any) map[string]any {
		return map[string]any{"revision": revision, "changes": changes}
	}

	var off settings.Fields
	request(a, "PATCH", fields, patch(baseline.Revision, change("storage_location", false)), 200, &off)
	if request(b, "PATCH", fields, patch(baseline.Revision, change("phone_number", false)), 409, nil) != "stale_revision" {
		t.Fatal("T17: stale tab must be rejected")
	}
	checkVisibility := func(location, supplierPhone bool) {
		t.Helper()
		state, err := settings.ReadVisibility(t.Context(), f.runtime)
		if err != nil || state.Enabled("storage_location") != location || state.Enabled("location_status") != location ||
			state.Enabled("storage_location_name_english") != location ||
			state.Enabled("storage_location_name_sinhala") != location ||
			state.Enabled("storage_location_name_tamil") != location ||
			state.Enabled("phone_number") != supplierPhone || !state.Enabled("admin_phone_number") {
			t.Fatalf("T02/T18: location inheritance or phone independence failed: %v", err)
		}
	}
	checkVisibility(false, true)

	migration, err := migrations.Files.ReadFile("00003_administration.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, seed, found := strings.Cut(string(migration), "INSERT INTO field_settings")
	if !found {
		t.Fatal("cannot locate seed")
	}
	if _, err := f.owner.ExecContext(t.Context(), "INSERT INTO field_settings"+seed); err != nil {
		t.Fatal(err)
	}
	checkVisibility(false, true)

	request(b, "PATCH", fields, patch(off.Revision, change("phone_number", false), change("not_a_field", false)), 422, nil)
	checkVisibility(false, true)
	if _, err := f.owner.Exec(`ALTER TABLE audit_events ADD CONSTRAINT force_m03_failure CHECK (action <> 'field_settings_updated') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	request(a, "PATCH", fields, patch(off.Revision, change("storage_location", true), change("phone_number", false)), 503, nil)
	if _, err := f.owner.Exec("ALTER TABLE audit_events DROP CONSTRAINT force_m03_failure"); err != nil {
		t.Fatal(err)
	}
	checkVisibility(false, true)

	var restored settings.Fields
	request(b, "PATCH", fields, patch(off.Revision, change("storage_location", true), change("phone_number", false)), 200, &restored)
	checkVisibility(true, false)
	// Two requests receive the same revision. Only one change may be applied.
	codes := make(chan int, 2)
	for index, key := range []string{"supplier_name", "company_name"} {
		cookie := []*http.Cookie{a, b}[index]
		go func() {
			body := mustJSON(t, patch(restored.Revision, change(key, false)))
			req, err := http.NewRequestWithContext(t.Context(), "PATCH", f.server.URL+"/api/v1"+fields, bytes.NewReader(body))
			if err != nil {
				codes <- 0
				return
			}
			req.AddCookie(cookie)
			req.Header.Set("Origin", testOrigin)
			req.Header.Set("Content-Type", "application/json")
			resp, err := f.server.Client().Do(req)
			if err != nil {
				codes <- 0
				return
			}
			resp.Body.Close()
			codes <- resp.StatusCode
		}()
	}
	if first, second := <-codes, <-codes; first+second != 200+409 || first == second {
		t.Fatalf("T17: concurrent writes returned %d and %d", first, second)
	}

	var latest settings.Fields
	request(a, "GET", fields, nil, 200, &latest)
	allOff, allOn := []map[string]any{}, []map[string]any{}
	for _, field := range baseline.Fields {
		allOff = append(allOff, change(field.Key, false))
		allOn = append(allOn, change(field.Key, true))
	}
	request(a, "PATCH", fields, patch(latest.Revision, allOff...), 200, &latest)
	for _, field := range latest.Fields {
		if field.Enabled {
			t.Fatalf("T18: switch %s did not turn off", field.Key)
		}
	}
	disabledRevision := latest.Revision
	request(a, "PATCH", fields, patch(disabledRevision, allOn...), 200, &latest)
	for _, field := range latest.Fields {
		if !field.Enabled {
			t.Fatalf("T18: switch %s did not restore", field.Key)
		}
	}
	if latest.Revision == baseline.Revision {
		t.Fatal("T18: restored values must not allow a stale revision to apply")
	}
	request(a, "PATCH", fields, json.RawMessage(`{"revision":"`+latest.Revision+`","changes":[{"key":"phone_number","enabled":true,"enabled":false}]}`), 400, nil)

	var initial, current settings.Languages
	request(a, "GET", langs, nil, 200, &initial)
	input := initial
	input.Default, input.English, input.Sinhala, input.Tamil = "ta", false, false, false
	request(a, "PATCH", langs, input, 422, nil)
	input.Tamil = true
	request(a, "PATCH", langs, input, 200, &current)
	request(b, "PATCH", langs, initial, 409, nil)
	f.request(t, "PATCH", "/me", testOrigin, a, map[string]string{"preferred_language": "si"}, 422)
	if _, err := f.runtime.ExecContext(t.Context(), "DELETE FROM language_settings"); err == nil {
		t.Fatal("runtime can remove singleton")
	}
	if _, err := f.owner.ExecContext(t.Context(), "INSERT INTO language_settings VALUES ('en',true,true,true)"); err == nil {
		t.Fatal("store language settings allow a second row")
	}
	initial.Revision = current.Revision
	request(a, "PATCH", langs, initial, 200, nil)
	f.request(t, "DELETE", "/sessions/current", testOrigin, a, nil, 204)
	request(a, "GET", fields, nil, 401, nil)
	request(a, "GET", langs, nil, 401, nil)
	t.Log("T17 stale and concurrent settings writes rejected; T18 all 170 switches and all 310 workbook placements verified; T02 parent and child state restored")
}

func TestAdministrationSuppliers(t *testing.T) {
	f := testIdentity(t)
	ctx := t.Context()
	password := rand.Text()
	if err := identity.AddAdmin(ctx, f.owner, "suppliers.demo", "Synthetic Admin", password, true); err != nil {
		t.Fatal(err)
	}
	admin := f.login(t, "suppliers.demo", password, nil)
	cookie := admin.Cookie
	request := func(method, path string, body any, status int, out any) string {
		t.Helper()
		return adminRequest(t, f, cookie, method, path, body, status, out)
	}
	const suppliers = "/suppliers"
	adminRequest(t, f, nil, "GET", suppliers, nil, 401, nil)
	adminRequest(t, f, nil, "GET", suppliers+"/lookup", nil, 401, nil)
	f.request(t, "POST", suppliers, "https://other.example.invalid", cookie, map[string]string{"supplier_name": "A"}, 403)

	profile := f.request(t, "PATCH", "/me", testOrigin, cookie, map[string]string{
		"phone_number": "0700000001", "current_password": password,
	}, 200).Profile
	if profile.PhoneNumber == nil {
		t.Fatal("fixture profile has no contact")
	}
	request("POST", suppliers, map[string]string{"company_name": "  "}, 422, nil)
	request("POST", suppliers, map[string]string{"supplier_name": "Farm", "phone_number": "not-a-phone"}, 422, nil)
	request("POST", suppliers, map[string]string{"supplier_name": "Farm", "email_address": "<contact@invalid.example>"}, 422, nil)
	input := map[string]any{"company_name": "Example Farm", "phone_number": "071 234-5678",
		"email_address": "sales@example.invalid", "contact_person": "Example Contact", "notes": "Line 1\nLine 2"}
	var first, other catalogue.Supplier
	request("POST", suppliers, input, 201, &first)
	if first.Phone == nil || *first.Phone != "071 234-5678" || first.Notes == nil {
		t.Fatal("supplier phone formatting or notes lost")
	}
	input["company_name"], input["phone_number"] = " example  farm ", "0712345678"
	if request("POST", suppliers, input, 409, nil) != "possible_duplicate" {
		t.Fatal("matching normalized company and contact did not signal a possible duplicate")
	}
	input["confirm_duplicate"], input["phone_number"] = true, "0722345678"
	request("POST", suppliers, input, 201, &other)
	if other.ID == first.ID {
		t.Fatal("confirmed duplicate must be a separate supplier")
	}

	var page catalogue.Page
	request("GET", suppliers+"?q="+url.QueryEscape("071 234 5678"), nil, 200, &page)
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != first.ID {
		t.Fatal("T03: normalized phone search did not preserve its leading zero")
	}
	request("GET", suppliers+"?q=EXAMPLE&limit=1", nil, 200, &page)
	if page.Total != 2 || page.Next == nil || len(page.Items) != 1 {
		t.Fatal("paginated search must return full filtered total and a cursor")
	}
	cursor, firstPageID := *page.Next, page.Items[0].ID
	request("GET", suppliers+"?q=EXAMPLE&limit=1&cursor="+cursor, nil, 200, &page)
	if page.Total != 2 || page.Next != nil || len(page.Items) != 1 || page.Items[0].ID == firstPageID {
		t.Fatal("second supplier page is unstable")
	}
	request("GET", suppliers+"?limit=0", nil, 400, nil)

	const fields = "/settings/fields"
	var config settings.Fields
	request("GET", fields, nil, 200, &config)
	fieldChange := func(keys []string, enabled bool) {
		t.Helper()
		var changes []map[string]any
		for _, key := range keys {
			changes = append(changes, map[string]any{"key": key, "enabled": enabled})
		}
		request("PATCH", fields, map[string]any{"revision": config.Revision, "changes": changes}, 200, &config)
	}
	fieldChange([]string{"phone_number"}, false)
	page = catalogue.Page{}
	request("GET", suppliers+"?q=0712345678", nil, 200, &page)
	if page.Total != 0 {
		t.Fatal("hidden supplier phone is searchable")
	}
	var hidden catalogue.Supplier
	request("GET", suppliers+"/"+first.ID, nil, 200, &hidden)
	if hidden.Phone != nil || hidden.Revision != first.Revision {
		t.Fatal("hidden supplier phone leaked in details or changed its record revision")
	}
	verified := f.request(t, "GET", "/me", "", cookie, nil, 200).Profile
	if verified.PhoneNumber == nil || *verified.PhoneNumber != *profile.PhoneNumber {
		t.Fatal("T18: supplier phone switch affected the administrator phone")
	}
	request("PATCH", suppliers+"/"+first.ID, map[string]string{"revision": first.Revision, "phone_number": "0712223333"}, 422, nil)
	request("PATCH", suppliers+"/"+first.ID, map[string]string{"revision": first.Revision, "city": "Example Town"}, 200, &hidden)
	request("PATCH", suppliers+"/"+first.ID, map[string]string{"revision": first.Revision, "city": "Stale Town"}, 409, nil)
	fieldChange([]string{"phone_number"}, true)
	var restored catalogue.Supplier
	request("GET", suppliers+"/"+first.ID, nil, 200, &restored)
	if restored.Phone == nil || *restored.Phone != *first.Phone || restored.City == nil || *restored.City != "Example Town" {
		t.Fatal("hidden phone was not preserved across edits and restoration")
	}
	fieldChange([]string{"supplier_name", "company_name"}, false)
	request("POST", suppliers, map[string]string{"supplier_name": "Hidden"}, 422, nil)
	request("PATCH", suppliers+"/"+first.ID, map[string]string{"revision": restored.Revision, "city": "Allowed edit"}, 200, &restored)
	fieldChange([]string{"supplier_name", "company_name"}, true)

	if _, err := f.owner.ExecContext(ctx, `CREATE TABLE fixture_receipts (
		supplier_id uuid NOT NULL REFERENCES suppliers (supplier_id) ON DELETE RESTRICT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.owner.ExecContext(ctx, "INSERT INTO fixture_receipts VALUES ($1)", first.ID); err != nil {
		t.Fatal(err)
	}
	checkPurchase := func(want error) {
		t.Helper()
		tx, err := f.runtime.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		err = catalogue.LockActiveSupplier(ctx, tx, first.ID)
		if !errors.Is(err, want) {
			t.Fatalf("purchase eligibility: got %v, want %v", err, want)
		}
	}
	checkPurchase(nil)
	request("PATCH", suppliers+"/"+first.ID, map[string]string{"revision": restored.Revision, "supplier_status": "inactive"}, 200, &restored)
	checkPurchase(database.InvalidField("supplier_id"))
	var lookup catalogue.Lookup
	request("GET", suppliers+"/lookup?q=example", nil, 200, &lookup)
	if lookup.Total != 1 || len(lookup.Items) != 1 || lookup.Items[0].ID != other.ID {
		t.Fatal("T03: inactive supplier is eligible on the purchase lookup")
	}
	request("GET", suppliers+"?status=inactive", nil, 200, &page)
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != first.ID {
		t.Fatal("inactive suppliers must remain available in the directory")
	}
	var count int
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM fixture_receipts JOIN suppliers USING (supplier_id)
		WHERE supplier_id = $1 AND supplier_status = 'inactive'`, first.ID).Scan(&count); err != nil || count != 1 {
		t.Fatal("T03: deactivation lost the historical supplier reference")
	}
	if _, err := f.runtime.ExecContext(ctx, "DELETE FROM suppliers WHERE supplier_id = $1", other.ID); err == nil {
		t.Fatal("application role can delete suppliers")
	}
	if _, err := f.owner.ExecContext(ctx, "DELETE FROM suppliers WHERE supplier_id = $1", first.ID); err == nil {
		t.Fatal("supplier with synthetic receipt reference could be deleted")
	}
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM audit_events WHERE entity_type = 'supplier'
		AND (changes::text LIKE '%0712345678%' OR changes::text LIKE '%Example Town%' OR changes::text LIKE '%sales@%')`).Scan(&count); err != nil || count != 0 {
		t.Fatal("supplier values leaked into operational audit")
	}
	t.Log("T03 normalized search, supplier history via a synthetic restricted reference, inactive lookup rejection; T18 hidden supplier phone preserved independently of profile phone")
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
