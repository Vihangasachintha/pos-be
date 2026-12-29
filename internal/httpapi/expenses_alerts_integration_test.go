//go:build integration

package httpapi_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"herathsuperpos/backend/internal/alerts"
	"herathsuperpos/backend/internal/expenses"
	"herathsuperpos/backend/internal/identity"
	"herathsuperpos/backend/internal/inventory"
	"herathsuperpos/backend/internal/settings"
)

func m09Write(t *testing.T, f identityFixture, cookie *http.Cookie, method, path, key string, body any) saleResponse {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, f.server.URL+"/api/v1"+path, bytes.NewReader(mustJSON(t, body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", testOrigin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return saleResponse{status: resp.StatusCode, trace: resp.Header.Get("X-Request-ID"), body: payload}
}

func m09Preferences(t *testing.T, f identityFixture, cookie *http.Cookie, changes map[string]any) alerts.Preferences {
	t.Helper()
	var current alerts.Preferences
	adminRequest(t, f, cookie, "GET", "/notification-settings", nil, 200, &current)
	changes["revision"] = current.Revision
	expectSaleResponse(t, m09Write(t, f, cookie, "PUT", "/notification-settings", identity.RequestID(), changes), 200, "", &current)
	return current
}

func m09Midnight(t *testing.T) time.Time {
	t.Helper()
	zone, err := time.LoadLocation("Asia/Colombo")
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().In(zone)
	return time.Date(today.Year(), today.Month(), today.Day()+1, 0, 0, 0, 0, zone)
}

func TestExpensesAndReminderLifecycle(t *testing.T) {
	f := testIdentity(t)
	ctx := t.Context()
	cookie := catalogueSession(t, f)
	date := m09Midnight(t)
	bill := map[string]any{"expense_description": "Electricity", "expense_amount": "1200.50",
		"expense_date": date.AddDate(0, 0, -1).Format(time.DateOnly), "due_date": date.Format(time.DateOnly), "notes": "Synthetic bill"}
	path := "/expenses"
	key := identity.RequestID()
	expectSaleResponse(t, m09Write(t, f, nil, "POST", path, key, bill), 401, "authentication_required", nil)
	adminRequest(t, f, nil, "GET", "/notifications", nil, 401, nil)
	m09Preferences(t, f, cookie, map[string]any{"expense_due_alerts_enabled": true, "expense_warning_days": 1, "notification_language": "si"})

	bill["expense_amount"] = "1200.501"
	expectSaleResponse(t, m09Write(t, f, cookie, "POST", path, key, bill), 422, "invalid_field", nil)
	bill["expense_amount"] = "0"
	expectSaleResponse(t, m09Write(t, f, cookie, "POST", path, key, bill), 422, "invalid_field", nil)
	bill["expense_amount"] = "1200.50"
	bill["payment_status"] = "paid"
	expectSaleResponse(t, m09Write(t, f, cookie, "POST", path, key, bill), 422, "invalid_field", nil)
	delete(bill, "payment_status")

	// An audit failure after the insert must roll back the bill and command together.
	if _, err := f.owner.Exec(`CREATE FUNCTION fail_expense_audit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF NEW.action='create_expense' THEN RAISE EXCEPTION 'synthetic audit failure'; END IF; RETURN NEW; END $$;
		CREATE TRIGGER fail_expense_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_expense_audit()`); err != nil {
		t.Fatal(err)
	}
	expectSaleResponse(t, m09Write(t, f, cookie, "POST", path, key, bill), 503, "unavailable", nil)
	var amount int
	if err := f.owner.QueryRow("SELECT count(*) FROM expenses").Scan(&amount); err != nil || amount != 0 {
		t.Fatalf("expense survived rollback: %d, %v", amount, err)
	}
	if _, err := f.owner.Exec("DROP TRIGGER fail_expense_audit ON audit_events"); err != nil {
		t.Fatal(err)
	}
	var created, replayed expenses.Expense
	expectSaleResponse(t, m09Write(t, f, cookie, "POST", path, key, bill), 201, "", &created)
	expectSaleResponse(t, m09Write(t, f, cookie, "POST", path, key, bill), 200, "", &replayed)
	if created.ID != replayed.ID {
		t.Fatal("expense replay changed the identity")
	}
	bill["expense_amount"] = "1350.00"
	expectSaleResponse(t, m09Write(t, f, cookie, "POST", path, key, bill), 409, "command_key_conflict", nil)

	var actor string
	if err := f.owner.QueryRow("SELECT admin_id FROM admin_accounts").Scan(&actor); err != nil {
		t.Fatal(err)
	}
	scanner := alerts.New(f.runtime)
	register := expenses.New(f.runtime)
	check := func(at time.Time, state string, upcoming, overdue, events int) alerts.Event {
		t.Helper()
		if err := scanner.Scan(ctx, at); err != nil {
			t.Fatal(err)
		}
		page, err := register.List(ctx, actor, expenses.Query{From: *created.Date, To: *created.Date, Limit: 1}, at)
		if err != nil || len(page.Items) != 1 || *page.Items[0].DueState != state || *page.Summary.Total != "1200.50" ||
			*page.Summary.Count != 1 || *page.Summary.DueSoon != upcoming || *page.Summary.Overdue != overdue {
			t.Fatalf("expense totals or deadline state: %+v, %v", page, err)
		}
		var inbox alerts.Inbox
		adminRequest(t, f, cookie, "GET", "/notifications", nil, 200, &inbox)
		if len(inbox.Items) != events {
			t.Fatalf("%s active notices: %d, want %d", state, len(inbox.Items), events)
		}
		if events == 0 {
			return alerts.Event{}
		}
		event := inbox.Items[0]
		if *event.Type != "expense_"+state || *event.Expense != created.ID || event.Language != "si" || event.Product != nil || event.Batch != nil {
			t.Fatalf("wrong expense event: %+v", event)
		}
		return event
	}
	event := check(date.Add(-time.Second), "due_soon", 1, 0, 1)
	if next := check(date.Add(-time.Second), "due_soon", 1, 0, 1); next.ID != event.ID || !next.Unread {
		t.Fatal("reading inbox or rescanning changed the open event")
	}
	adminRequest(t, f, cookie, "POST", "/notifications/"+event.ID+"/read", map[string]any{}, 204, nil)
	adminRequest(t, f, cookie, "POST", "/notifications/"+event.ID+"/read", map[string]any{}, 204, nil)
	if read := check(date.Add(-time.Second), "due_soon", 1, 0, 1); read.Unread || !read.Active || read.Read == nil || read.Resolved != nil {
		t.Fatal("acknowledgment must leave the expense event active")
	}
	if today := check(date, "due_today", 1, 0, 1); today.ID == event.ID {
		t.Fatal("due today reused the prior event")
	}
	check(date.AddDate(0, 0, 1), "overdue", 0, 1, 1)

	paid := map[string]any{"revision": created.Revision, "payment_status": "paid", "paid_at": date.Format(time.RFC3339)}
	path += "/" + created.ID
	key = identity.RequestID()
	var saved expenses.Expense
	expectSaleResponse(t, m09Write(t, f, cookie, "PATCH", path, key, paid), 200, "", &saved)
	expectSaleResponse(t, m09Write(t, f, cookie, "PATCH", path, key, paid), 200, "", nil)
	expectSaleResponse(t, m09Write(t, f, cookie, "PATCH", path, identity.RequestID(), paid), 409, "stale_revision", nil)
	check(date.AddDate(0, 0, 1), "paid", 0, 0, 0)
	var history alerts.Inbox
	adminRequest(t, f, cookie, "GET", "/notifications?state=resolved&limit=2", nil, 200, &history)
	if len(history.Items) != 2 || history.Next == "" {
		t.Fatal("resolution history did not paginate")
	}
	adminRequest(t, f, cookie, "GET", "/notifications?state=resolved&limit=2&cursor="+history.Next, nil, 200, &history)
	if len(history.Items) != 1 || history.Items[0].ID != event.ID || history.Items[0].Read == nil || history.Items[0].Resolved == nil {
		t.Fatal("old read event was not retained as resolved history")
	}

	var fields settings.Fields
	adminRequest(t, f, cookie, "GET", "/settings/fields", nil, 200, &fields)
	adminRequest(t, f, cookie, "PATCH", "/settings/fields", map[string]any{"revision": fields.Revision,
		"changes": []map[string]any{{"key": "expense_notes", "enabled": false}}}, 200, nil)
	expectSaleResponse(t, m09Write(t, f, cookie, "PATCH", path, identity.RequestID(),
		map[string]any{"revision": saved.Revision, "notes": nil}), 422, "field_hidden", nil)
	expectSaleResponse(t, m09Write(t, f, cookie, "PATCH", path, identity.RequestID(),
		map[string]any{"revision": saved.Revision, "expense_description": "Electricity bill"}), 200, "", &saved)
	var notes string
	if err := f.owner.QueryRow("SELECT notes FROM expenses WHERE expense_id=$1", saved.ID).Scan(&notes); err != nil ||
		notes != "Synthetic bill" || saved.Notes != nil {
		t.Fatal("editing with hidden notes must preserve them in storage and omit them from the response")
	}
	expectSaleResponse(t, m09Write(t, f, cookie, "POST", "/expenses", identity.RequestID(), map[string]any{
		"expense_description": "Undated expense", "expense_amount": "20.25", "expense_date": *created.Date,
	}), 201, "", nil)
	var page expenses.Page
	adminRequest(t, f, cookie, "GET", "/expenses?limit=1&from="+*created.Date+"&to="+*created.Date, nil, 200, &page)
	if len(page.Items) != 1 || page.Next == "" || *page.Summary.Total != "1220.75" || *page.Summary.Count != 2 {
		t.Fatalf("first page totals must cover the entire filtered set: %+v", page)
	}
	adminRequest(t, f, cookie, "GET", "/expenses?limit=1&cursor="+page.Next+"&from="+*created.Date+"&to="+*created.Date, nil, 200, &page)
	if len(page.Items) != 1 || *page.Summary.Total != "1220.75" || *page.Summary.Count != 2 {
		t.Fatal("pagination changed the spending totals")
	}
	t.Log("T10: Colombo deadline transition, acknowledgment, whole-period spending and resolution on payment verified")
}

func TestAlertWorkersAndStockBoundaries(t *testing.T) {
	f := testIdentity(t)
	ctx := t.Context()
	cookie := catalogueSession(t, f)
	password := rand.Text()
	if err := identity.AddAdmin(ctx, f.owner, "alert.second", "Second synthetic admin", password, false); err != nil {
		t.Fatal(err)
	}
	second := f.login(t, "alert.second", password, nil)
	for i, recipient := range []*http.Cookie{cookie, second.Cookie} {
		language := []string{"en", "ta"}[i]
		m09Preferences(t, f, recipient, map[string]any{"low_stock_alerts_enabled": true, "near_expiry_alerts_enabled": true,
			"expiry_date_alerts_enabled": true, "expiry_warning_days": 2, "notification_language": language})
	}
	var secondPrefs alerts.Preferences
	adminRequest(t, f, second.Cookie, "GET", "/notification-settings", nil, 200, &secondPrefs)
	expectSaleResponse(t, m09Write(t, f, second.Cookie, "PUT", "/notification-settings", identity.RequestID(),
		map[string]any{"revision": secondPrefs.Revision, "expiry_warning_days": -1}), 422, "invalid_field", nil)
	setZero := map[string]any{"revision": secondPrefs.Revision, "expense_warning_days": 0}
	key := identity.RequestID()
	var zeroWindow alerts.Preferences
	expectSaleResponse(t, m09Write(t, f, second.Cookie, "PUT", "/notification-settings", key, setZero), 200, "", &zeroWindow)
	m09Preferences(t, f, second.Cookie, map[string]any{"expense_warning_days": 7})
	expectSaleResponse(t, m09Write(t, f, second.Cookie, "PUT", "/notification-settings", key, setZero), 200, "", &secondPrefs)
	if zeroWindow.Revision != secondPrefs.Revision || *secondPrefs.ExpenseDays != 0 {
		t.Fatal("preference replay did not return the original result")
	}

	midnight := m09Midnight(t)
	product := createStockProduct(t, f, cookie, "M09-LOTS", "piece")
	zero := createStockProduct(t, f, cookie, "M09-ZERO", "piece")
	rows := []map[string]string{}
	for _, lot := range []struct{ name, date string }{
		{"A", midnight.Format(time.DateOnly)}, {"B", midnight.Format(time.DateOnly)},
		{"last day", midnight.AddDate(0, 0, 1).Format(time.DateOnly)},
		{"outside", midnight.AddDate(0, 0, 2).Format(time.DateOnly)}, {"undated", ""},
	} {
		row := map[string]string{"product_id": product.ID, "batch_number": lot.name, "received_quantity": "1", "unit_purchase_cost": "1"}
		if lot.date != "" {
			row["expiry_date"] = lot.date
		}
		rows = append(rows, row)
	}
	saleOpening(t, f, cookie, rows...)
	s := alerts.New(f.runtime)
	twoScans := func(at time.Time) {
		t.Helper()
		done := make(chan error, 2)
		for range 2 {
			go func() { done <- s.Scan(ctx, at) }()
		}
		for range 2 {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
	}
	before := midnight.Add(-time.Second)
	twoScans(before)
	check := func(recipient *http.Cookie, language string, expected map[string]int) alerts.Inbox {
		t.Helper()
		var inbox alerts.Inbox
		adminRequest(t, f, recipient, "GET", "/notifications", nil, 200, &inbox)
		found := map[string]int{}
		for _, event := range inbox.Items {
			if event.Language != language || !event.Active {
				t.Fatalf("wrong recipient language or state: %+v", event)
			}
			if event.Batch != nil && (event.Product == nil || *event.Product != product.ID) {
				t.Fatal("batch lost its product link")
			}
			found[*event.Type]++
		}
		if len(found) != len(expected) {
			t.Fatalf("event states: %v, want %v", found, expected)
		}
		for kind, count := range expected {
			if found[kind] != count {
				t.Fatalf("event counts: %v, want %v", found, expected)
			}
		}
		return inbox
	}
	previous := check(cookie, "en", map[string]int{"near_expiry": 3, "low_stock": 1})
	check(second.Cookie, "ta", map[string]int{"near_expiry": 3, "low_stock": 1})
	adminRequest(t, f, second.Cookie, "POST", "/notifications/"+previous.Items[0].ID+"/read", map[string]any{}, 404, nil)

	// With the worker stopped, stock eligibility still changes at the start of the trade day.
	tx, err := f.runtime.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = inventory.New(f.runtime).Issue(ctx, tx, second.Profile.AdminID, identity.RequestID(), identity.RequestID(),
		midnight, []inventory.IssueRequest{{ProductID: product.ID, Quantity: "4"}})
	tx.Rollback()
	if !errors.Is(err, inventory.ErrInsufficientStock) {
		t.Fatalf("worker downtime allowed issue from expired stock: %v", err)
	}

	// Restart after missing midnight twice, including two competing workers.
	twoScans(midnight.Add(15 * time.Minute))
	twoScans(midnight.Add(16 * time.Minute))
	expected := map[string]int{"near_expiry": 2, "expired": 2, "low_stock": 1}
	check(cookie, "en", expected)
	check(second.Cookie, "ta", expected)
	saleOpening(t, f, cookie, map[string]string{"product_id": zero.ID, "received_quantity": "1", "unit_purchase_cost": "1"})
	twoScans(midnight.Add(17 * time.Minute))
	delete(expected, "low_stock")
	check(cookie, "en", expected)
	check(second.Cookie, "ta", expected)
	var duplicates int
	err = f.owner.QueryRow(`SELECT count(*) FROM (
		SELECT admin_id,notification_type,coalesce(product_id,batch_id,expense_id)
		FROM notifications WHERE resolved_at IS NULL GROUP BY 1,2,3 HAVING count(*)>1) d`).Scan(&duplicates)
	if err != nil || duplicates != 0 {
		t.Fatalf("open duplicates: %d, %v", duplicates, err)
	}
	var failed bool
	err = f.owner.QueryRow(`SELECT EXISTS(SELECT FROM notifications WHERE product_id IS NOT NULL AND batch_id IS NOT NULL)`).Scan(&failed)
	if err != nil || failed {
		t.Fatal("notification subject invariant violated")
	}
	t.Log("T11 and T19: competing scans, missed midnight, zero and undated stock, distinct batches, and replenishment verified")
}
