//go:build integration

package httpapi_test

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/identity"
	"herathsuperpos/backend/internal/inventory"
	"herathsuperpos/backend/internal/settings"
)

type stockPostResponse struct {
	ID     string `json:"id"`
	Code   string `json:"code"`
	Row    *int   `json:"row_index"`
	Status int    `json:"-"`
}

func postStockHTTP(t *testing.T, f identityFixture, cookie *http.Cookie, key string, body any) stockPostResponse {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), "POST", f.server.URL+"/api/v1/stock-receipts", bytes.NewReader(mustJSON(t, body)))
	if err != nil {
		t.Error(err)
		return stockPostResponse{}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", testOrigin)
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response, err := f.server.Client().Do(request)
	if err != nil {
		t.Error(err)
		return stockPostResponse{}
	}
	defer response.Body.Close()
	out := stockPostResponse{Status: response.StatusCode}
	if err := json.NewDecoder(response.Body).Decode(&out); err != nil {
		t.Error(err)
	}
	if response.Header.Get("X-Request-ID") == "" || response.Header.Get("X-Request-ID") == key ||
		response.Header.Get("Cache-Control") != "no-store" ||
		(out.ID != "" && response.Header.Get("Location") != "/api/v1/stock-receipts/"+out.ID) {
		t.Error("receipt response headers violate tracing, location or cache requirements")
	}
	return out
}

func createStockProduct(t *testing.T, f identityFixture, cookie *http.Cookie, sku, unit string) catalogue.Product {
	t.Helper()
	var product catalogue.Product
	adminRequest(t, f, cookie, "POST", "/products", map[string]string{
		"sku": sku, "product_name_english": "Stock fixture " + sku, "unit_of_measure": unit,
		"unit_selling_price": "140", "product_status": "active",
	}, 201, &product)
	return product
}

func TestPostStockReceipts(t *testing.T) {
	f := testIdentity(t)
	cookie := catalogueSession(t, f)
	product := createStockProduct(t, f, cookie, "00017", "piece")
	var supplier catalogue.Supplier
	adminRequest(t, f, cookie, "POST", "/suppliers", map[string]string{"company_name": "Supplier"}, 201, &supplier)
	var location inventory.Location
	adminRequest(t, f, cookie, "POST", "/stock-locations", map[string]string{"storage_location_name": "Warehouse"}, 201, &location)

	post := func(want int, code, key string, body map[string]any) stockPostResponse {
		t.Helper()
		got := postStockHTTP(t, f, cookie, key, body)
		if got.Status != want || got.Code != code {
			t.Fatalf("receipt got %#v, want HTTP %d code %q", got, want, code)
		}
		return got
	}
	expiry := time.Now().AddDate(0, 0, 10).Format(time.DateOnly)
	arrival := time.Now().Add(-time.Hour).UTC()
	billDate := arrival.AddDate(0, 0, 5).Format(time.DateOnly)
	line := map[string]string{"product_id": product.ID, "batch_number": "00017", "received_quantity": "10",
		"expiry_date": expiry, "unit_purchase_cost": "80", "storage_location_id": location.ID}
	body := map[string]any{"kind": "purchase", "supplier_id": supplier.ID, "supplier_invoice_number": "00042",
		"supplier_billing_date": billDate, "received_at": arrival.Format(time.RFC3339),
		"rows": []map[string]string{line}}
	firstKey := identity.RequestID()
	if got := postStockHTTP(t, f, nil, firstKey, body); got.Status != 401 {
		t.Fatalf("anonymous receipt got %#v", got)
	}
	post(400, "invalid_request", "", body)
	body["received_at"] = "2000-01-01T10:00:00+24:00"
	post(422, "invalid_field", firstKey, body)
	body["received_at"] = arrival.Format(time.RFC3339)
	body["supplier_billing_date"] = "2026-02-30"
	post(422, "invalid_field", firstKey, body)
	body["supplier_billing_date"] = billDate
	first := post(201, "", firstKey, body)
	if first.ID == "" {
		t.Fatal("first receipt has no ID")
	}
	if got := post(409, "duplicate_supplier_invoice", identity.RequestID(), body); got.ID != "" {
		t.Fatal("duplicate supplier invoice returned a new receipt")
	}
	line["received_quantity"], line["unit_purchase_cost"] = "10.000000", "80.00"
	if got := post(200, "", firstKey, body); got.ID != first.ID {
		t.Fatal("canonical decimal replay changed the receipt")
	}
	line["received_quantity"] = "10.1"
	if got := post(422, "invalid_field", identity.RequestID(), body); got.Row == nil || *got.Row != 0 {
		t.Fatalf("invalid quantity did not identify the first batch: %#v", got)
	}
	line["received_quantity"] = "11"
	post(409, "stock_receipt_key_conflict", firstKey, body)
	line["received_quantity"] = "10"
	password := rand.Text()
	if err := identity.AddAdmin(t.Context(), f.owner, "other.admin", "Other Admin", password, false); err != nil {
		t.Fatal(err)
	}
	other := f.login(t, "other.admin", password, nil).Cookie
	if got := postStockHTTP(t, f, other, firstKey, body); got.Status != 409 || got.ID != "" {
		t.Fatalf("another actor could access a command result: %#v", got)
	}

	var fields settings.Fields
	adminRequest(t, f, cookie, "GET", "/settings/fields", nil, 200, &fields)
	setLocation := func(enabled bool) {
		t.Helper()
		adminRequest(t, f, cookie, "PATCH", "/settings/fields", map[string]any{"revision": fields.Revision,
			"changes": []map[string]any{{"key": "storage_location", "enabled": enabled}}}, 200, &fields)
	}
	setLocation(false)
	secondKey := identity.RequestID()
	line["received_quantity"], line["unit_purchase_cost"] = "5", "100"
	line["batch_number"], body["supplier_invoice_number"] = "00018", "00043"
	results := make(chan stockPostResponse, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			results <- postStockHTTP(t, f, cookie, secondKey, body)
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a.Status > b.Status {
		a, b = b, a
	}
	if a.Status != 200 || b.Status != 201 || a.ID == "" || a.ID != b.ID {
		t.Fatalf("concurrent identical requests returned %#v and %#v", a, b)
	}

	var masked inventory.ReceiptDetail
	adminRequest(t, f, cookie, "GET", "/stock-receipts/"+a.ID, nil, 200, &masked)
	if len(masked.Rows) != 1 || masked.Rows[0].LocationID != nil {
		t.Fatalf("T02 location was visible while disabled: %#v", masked)
	}
	setLocation(true)
	for id, expected := range map[string]string{first.ID: location.ID, a.ID: inventory.DefaultLocationID} {
		var receipt inventory.ReceiptDetail
		adminRequest(t, f, cookie, "GET", "/stock-receipts/"+id, nil, 200, &receipt)
		if receipt.BillingDate == nil || *receipt.BillingDate != billDate || receipt.ReceivedAt == nil ||
			!receipt.ReceivedAt.Equal(arrival.Truncate(time.Second)) {
			t.Fatalf("bill date and arrival were not stored separately: %#v", receipt)
		}
		if len(receipt.Rows) != 1 || receipt.Rows[0].LocationID == nil || *receipt.Rows[0].LocationID != expected {
			t.Fatalf("T02 %s saved the wrong location: %#v", id, receipt)
		}
	}
	adminRequest(t, f, cookie, "PATCH", "/suppliers/"+supplier.ID, map[string]string{
		"revision": supplier.Revision, "supplier_status": "inactive",
	}, 200, nil)
	if got := post(200, "", secondKey, body); got.ID != a.ID {
		t.Fatal("T03 replay failed after supplier deactivation")
	}
	body["supplier_invoice_number"] = "00044"
	post(422, "invalid_field", identity.RequestID(), body)
	adminRequest(t, f, cookie, "GET", "/stock-receipts/"+a.ID, nil, 200, &masked)
	if masked.SupplierID == nil || *masked.SupplierID != supplier.ID {
		t.Fatal("T03 history lost its actual inactive supplier")
	}

	var page catalogue.ProductPage
	adminRequest(t, f, cookie, "GET", "/products?stock_status=in_stock", nil, 200, &page)
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].Available == nil || *page.Items[0].Available != "15.000000" ||
		page.Items[0].NearestExpiry == nil || *page.Items[0].NearestExpiry != expiry {
		t.Fatalf("catalogue does not reflect the posted receipts: %#v", page)
	}
	var quantity, value string
	var receipts, batches, commands, audits int
	var reconciled bool
	err := f.owner.QueryRow(`SELECT
		(SELECT count(*) FROM stock_receipts), (SELECT count(*) FROM stock_batches),
		(SELECT count(*) FROM command_receipts WHERE completed_at IS NOT NULL),
		(SELECT count(*) FROM audit_events WHERE action = 'stock_receipt_posted'),
		sum(b.on_hand_quantity)::text, round(sum(b.on_hand_quantity * lot.unit_purchase_cost), 2)::text,
		bool_and(b.on_hand_quantity = (SELECT sum(m.quantity_change) FROM stock_movements m
			WHERE m.batch_id = b.batch_id AND m.product_id = b.product_id
				AND m.storage_location_id = b.storage_location_id AND m.stock_condition = b.stock_condition))
		FROM stock_balances b JOIN stock_batches lot USING (batch_id, product_id)`).
		Scan(&receipts, &batches, &commands, &audits, &quantity, &value, &reconciled)
	if err != nil || receipts != 2 || batches != 2 || commands != 2 || audits != 2 ||
		quantity != "15.000000" || value != "1300.00" || !reconciled {
		t.Fatalf("T05 receipt %d batch %d command %d audit %d quantity %s cost %s reconciled %t: %v",
			receipts, batches, commands, audits, quantity, value, reconciled, err)
	}
	t.Log("T02 default and historical locations, T03 inactive supplier history and replay, T05 15 units, LKR 1,300.00 and exact ledger reconciliation")
}

func TestOpeningReceiptRollback(t *testing.T) {
	f := testIdentity(t)
	cookie := catalogueSession(t, f)
	product := createStockProduct(t, f, cookie, "00018", "kg")
	if _, err := f.owner.Exec(`CREATE FUNCTION inject_receipt_failure() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF TG_TABLE_NAME = 'stock_balances' OR EXISTS (SELECT FROM stock_movements) THEN
				RAISE EXCEPTION 'test write failure';
			END IF;
			RETURN NEW;
		END $$`); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"kind": "opening", "verification_reference": "Count # 42",
		"rows": []map[string]string{
			{"product_id": product.ID, "received_quantity": "0.750001", "unit_purchase_cost": "80", "stock_condition": "saleable"},
			{"product_id": product.ID, "received_quantity": "0.249999", "unit_purchase_cost": "100", "stock_condition": "held"},
		}}
	lines := body["rows"].([]map[string]string)
	lines[0]["expiry_date"] = "2000-01-01"
	if got := postStockHTTP(t, f, cookie, identity.RequestID(), body); got.Status != 422 || got.Code != "expired_receipt_lot" {
		t.Fatalf("expired lot returned %#v", got)
	}
	delete(lines[0], "expiry_date")
	key := identity.RequestID()
	for _, table := range []string{"stock_balances", "stock_movements"} {
		if _, err := f.owner.Exec("CREATE TRIGGER forced_receipt_failure BEFORE INSERT ON " + table +
			" FOR EACH ROW EXECUTE FUNCTION inject_receipt_failure()"); err != nil {
			t.Fatal(err)
		}
		if got := postStockHTTP(t, f, cookie, key, body); got.Status != 503 || got.ID != "" {
			t.Fatalf("forced failure at %s returned %#v", table, got)
		}
		var empty bool
		err := f.owner.QueryRow(`SELECT NOT EXISTS (SELECT FROM stock_receipts) AND NOT EXISTS (SELECT FROM stock_batches)
			AND NOT EXISTS (SELECT FROM stock_movements) AND NOT EXISTS (SELECT FROM stock_balances)
			AND NOT EXISTS (SELECT FROM command_receipts)
			AND NOT EXISTS (SELECT FROM audit_events WHERE action = 'opening_stock_posted')`).Scan(&empty)
		if err != nil || !empty {
			t.Fatalf("T13 left partial receipt data at %s: %v", table, err)
		}
		if _, err := f.owner.Exec("DROP TRIGGER forced_receipt_failure ON " + table); err != nil {
			t.Fatal(err)
		}
	}
	got := postStockHTTP(t, f, cookie, key, body)
	if got.Status != 201 || got.ID == "" {
		t.Fatalf("same key was unavailable after rollback: %#v", got)
	}
	var receipt inventory.ReceiptDetail
	adminRequest(t, f, cookie, "GET", "/stock-receipts/"+got.ID, nil, 200, &receipt)
	if receipt.Kind != "opening" || len(receipt.Rows) != 2 || receipt.Verification == nil || *receipt.Verification != "Count # 42" {
		t.Fatalf("opening receipt history is incomplete: %#v", receipt)
	}
	var loaded catalogue.Product
	adminRequest(t, f, cookie, "GET", "/products/"+product.ID, nil, 200, &loaded)
	if loaded.Available == nil || *loaded.Available != "0.750001" || !loaded.UnitLocked {
		t.Fatalf("opening saleable stock or unit lock is wrong: %#v", loaded)
	}
	if next := postStockHTTP(t, f, cookie, identity.RequestID(), body); next.Status != 409 || next.Code != "opening_stock_exists" {
		t.Fatalf("posted a second opening for the SKU: %#v", next)
	}
	t.Log("T13 rolled back the receipt before balance update and after the first movement, then recovered with the same key")
}
