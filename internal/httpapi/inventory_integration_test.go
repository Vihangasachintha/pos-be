//go:build integration

package httpapi_test

import (
	"net/url"
	"testing"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/inventory"
	"herathsuperpos/backend/internal/settings"
)

func stockReceiptFixture(t *testing.T, f identityFixture, product string, supplier *string, location string) string {
	t.Helper()
	var id string
	err := f.owner.QueryRowContext(t.Context(), `
		WITH receipt AS (
			INSERT INTO stock_receipts (supplier_id, supplier_invoice_number, supplier_billing_date, received_at)
			VALUES ($1::uuid, CASE WHEN $1 IS NOT NULL THEN '00042' END,
				CASE WHEN $1 IS NOT NULL THEN DATE '2026-12-23' END, '2026-12-24T10:00:00+05:30')
			RETURNING stock_receipt_id
		), batch AS (
			INSERT INTO stock_batches (stock_receipt_id, product_id, batch_number, received_quantity, unit_purchase_cost)
			SELECT stock_receipt_id, $2, '00017', 10, 80 FROM receipt
			RETURNING *
		), balance AS (
			INSERT INTO stock_balances (product_id, batch_id, storage_location_id, stock_condition, on_hand_quantity, updated_at)
			SELECT product_id, batch_id, $3, 'saleable', received_quantity, clock_timestamp() FROM batch
		), movement AS (
			INSERT INTO stock_movements (movement_date_and_time, movement_type, product_id, batch_id,
				storage_location_id, stock_condition, quantity_before, quantity_change, quantity_after,
				unit_cost, reference_number, reason, admin_id)
			SELECT clock_timestamp(), CASE WHEN $1 IS NULL THEN 'opening' ELSE 'receipt' END,
				product_id, batch_id, $3, 'saleable', 0, received_quantity, received_quantity, unit_purchase_cost,
				'fixture:' || stock_receipt_id::text, 'Test fixture', (SELECT admin_id FROM admin_accounts ORDER BY admin_id LIMIT 1)
			FROM batch
		)
		SELECT stock_receipt_id FROM receipt`, supplier, product, location).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestReceiptHistoryPages(t *testing.T) {
	f := testIdentity(t)
	cookie := catalogueSession(t, f)
	const path = "/stock-receipts"
	adminRequest(t, f, nil, "GET", path, nil, 401, nil)
	for _, invalid := range []string{"?limit=101", "?cursor=bad", "?q=one&q=two", "?active=true"} {
		adminRequest(t, f, cookie, "GET", path+invalid, nil, 400, nil)
	}
	list := func(query string) inventory.ReceiptPage {
		t.Helper()
		var page inventory.ReceiptPage
		adminRequest(t, f, cookie, "GET", path+query, nil, 200, &page)
		return page
	}
	if page := list(""); page.Items == nil || len(page.Items) != 0 || page.Next != nil {
		t.Fatalf("expected an empty receipt page, got %#v", page)
	}
	var product catalogue.Product
	var supplier catalogue.Supplier
	adminRequest(t, f, cookie, "POST", "/products", map[string]string{
		"sku": "HISTORY", "product_name_english": "Cartons", "unit_of_measure": "piece", "unit_selling_price": "100",
	}, 201, &product)
	adminRequest(t, f, cookie, "POST", "/suppliers", map[string]string{"company_name": "Example Supplies"}, 201, &supplier)
	purchase := stockReceiptFixture(t, f, product.ID, &supplier.ID, inventory.DefaultLocationID)
	openingA := stockReceiptFixture(t, f, product.ID, nil, inventory.DefaultLocationID)
	openingB := stockReceiptFixture(t, f, product.ID, nil, inventory.DefaultLocationID)
	if _, err := f.owner.ExecContext(t.Context(), `UPDATE stock_receipts SET received_at = received_at + interval '1 hour' WHERE stock_receipt_id = $1`, purchase); err != nil {
		t.Fatal(err)
	}
	if openingA < openingB {
		openingA, openingB = openingB, openingA
	}
	first := list("?limit=1")
	if len(first.Items) != 1 || first.Next == nil || *first.Next != purchase || first.Items[0].ID != purchase ||
		first.Items[0].Kind != "purchase" || first.Items[0].BatchCount != 1 || first.Items[0].ReceivedAt == nil {
		t.Fatalf("expected the latest purchase first, got %#v", first)
	}
	second := list("?limit=1&cursor=" + *first.Next)
	if len(second.Items) != 1 || second.Next == nil || *second.Next != openingA || second.Items[0].ID != openingA || second.Items[0].Kind != "opening" {
		t.Fatalf("expected the first opening receipt by ID, got %#v", second)
	}
	last := list("?limit=1&cursor=" + *second.Next)
	if len(last.Items) != 1 || last.Next != nil || last.Items[0].ID != openingB {
		t.Fatalf("expected the last opening receipt, got %#v", last)
	}
	for _, query := range []string{"00042", "EXAMPLE+SUPPLIES", purchase} {
		page := list("?q=" + query)
		if len(page.Items) != 1 || page.Items[0].ID != purchase || page.Items[0].Invoice == nil || *page.Items[0].Invoice != "00042" {
			t.Fatalf("search %q returned %#v", query, page)
		}
	}
	var fields settings.Fields
	adminRequest(t, f, cookie, "GET", "/settings/fields", nil, 200, &fields)
	adminRequest(t, f, cookie, "PATCH", "/settings/fields", map[string]any{"revision": fields.Revision,
		"changes": []map[string]any{
			{"key": "supplier", "enabled": false},
			{"key": "supplier_invoice_number", "enabled": false},
			{"key": "supplier_billing_date", "enabled": false},
			{"key": "received_at", "enabled": false},
		}}, 200, nil)
	page := list("?q=" + purchase)
	if len(page.Items) != 1 || page.Items[0].Supplier != nil || page.Items[0].SupplierID != nil ||
		page.Items[0].Invoice != nil || page.Items[0].BillingDate != nil || page.Items[0].ReceivedAt != nil {
		t.Fatalf("hidden fields were returned in history: %#v", page)
	}
	for _, query := range []string{"00042", "EXAMPLE+SUPPLIES"} {
		if page := list("?q=" + query); len(page.Items) != 0 {
			t.Fatalf("hidden fields were searchable: %#v", page)
		}
	}
}

func TestStockLocationsAndReceiptHistory(t *testing.T) {
	f := testIdentity(t)
	cookie := catalogueSession(t, f)
	call := func(method, path string, body any, status int, out any) string {
		t.Helper()
		return adminRequest(t, f, cookie, method, path, body, status, out)
	}
	const locations = "/stock-locations"
	adminRequest(t, f, nil, "GET", locations, nil, 401, nil)
	f.request(t, "POST", locations, "https://other.example.invalid", cookie, map[string]string{}, 403)
	var page inventory.LocationPage
	call("GET", locations, nil, 200, &page)
	if len(page.Items) != 1 || !page.Items[0].Default || page.Items[0].ID != inventory.DefaultLocationID {
		t.Fatalf("expected the permanent default location, got %#v", page)
	}
	defaultItem := page.Items[0]
	call("GET", locations+"?limit=0", nil, 400, nil)
	if code := call("PATCH", locations+"/"+defaultItem.ID, map[string]string{
		"revision": defaultItem.Revision, "location_status": "inactive",
	}, 409, nil); code != "default_location_required" {
		t.Fatalf("deactivating default returned %s", code)
	}
	if _, err := f.owner.Exec("DELETE FROM stock_locations WHERE storage_location_id = $1", defaultItem.ID); err == nil {
		t.Fatal("default location was deleted")
	}

	var created, location, unused inventory.Location
	const sinhala = "පසුපස කාමරය"
	const tamil = "பின்புற அறை"
	call("POST", locations, map[string]string{"storage_location_name": "Dry   Room"}, 201, &created)
	if code := call("POST", locations, map[string]string{"storage_location_name": " dry room "}, 409, nil); code != "duplicate_stock_location" {
		t.Fatalf("normalized duplicate returned %s", code)
	}
	call("PATCH", locations+"/"+created.ID, map[string]string{
		"revision": created.Revision, "storage_location_name": "Rear Room",
		"storage_location_name_sinhala": sinhala, "storage_location_name_tamil": tamil,
	}, 200, &location)
	if location.English == nil || *location.English != "Rear Room" || location.Sinhala == nil ||
		*location.Sinhala != sinhala || location.Tamil == nil || *location.Tamil != tamil || location.ID != created.ID {
		t.Fatalf("translation edit failed to preserve all three names and the original ID: %#v", location)
	}
	for _, name := range []string{sinhala, tamil} {
		call("GET", locations+"?q="+url.QueryEscape(name), nil, 200, &page)
		if len(page.Items) != 1 || page.Items[0].ID != location.ID {
			t.Fatalf("search by %q returned %#v", name, page)
		}
	}
	if code := call("POST", locations, map[string]string{"storage_location_name_tamil": "  " + tamil}, 409, nil); code != "duplicate_stock_location" {
		t.Fatalf("translated duplicate returned %s", code)
	}
	call("PATCH", locations+"/"+created.ID, map[string]string{
		"revision": created.Revision, "storage_location_name": "Stale name",
	}, 409, nil)
	call("POST", locations, map[string]string{"storage_location_name": "Closed Room"}, 201, &unused)
	call("PATCH", locations+"/"+unused.ID, map[string]string{
		"revision": unused.Revision, "location_status": "inactive",
	}, 200, nil)
	call("GET", locations+"?active=true&limit=1", nil, 200, &page)
	if len(page.Items) != 1 || page.Items[0].ID != defaultItem.ID || page.Next == nil {
		t.Fatalf("unexpected first location page: %#v", page)
	}
	call("GET", locations+"?active=true&limit=1&cursor="+*page.Next, nil, 200, &page)
	if len(page.Items) != 1 || page.Items[0].ID != location.ID || page.Next != nil {
		t.Fatalf("unexpected second location page: %#v", page)
	}
	var sinhalaOnly inventory.Location
	call("POST", locations, map[string]string{"storage_location_name_sinhala": "ගබඩාව"}, 201, &sinhalaOnly)
	if sinhalaOnly.English != nil || sinhalaOnly.Name == nil || *sinhalaOnly.Name != "ගබඩාව" {
		t.Fatalf("location with only a Sinhala name has the wrong fallback: %#v", sinhalaOnly)
	}
	call("PATCH", locations+"/"+sinhalaOnly.ID, map[string]string{
		"revision": sinhalaOnly.Revision, "storage_location_name_sinhala": "",
	}, 422, nil)

	var product catalogue.Product
	var supplier catalogue.Supplier
	call("POST", "/products", map[string]string{
		"sku": "00017", "product_name_english": "Cartons", "unit_of_measure": "piece", "unit_selling_price": "100",
	}, 201, &product)
	call("POST", "/suppliers", map[string]string{"company_name": "Example Supplies"}, 201, &supplier)
	id := stockReceiptFixture(t, f, product.ID, &supplier.ID, location.ID)
	if code := call("PATCH", locations+"/"+location.ID, map[string]string{
		"revision": location.Revision, "location_status": "inactive",
	}, 409, nil); code != "stock_location_occupied" {
		t.Fatalf("occupied location returned %s", code)
	}
	call("PATCH", "/suppliers/"+supplier.ID, map[string]string{
		"revision": supplier.Revision, "supplier_status": "inactive",
	}, 200, nil)
	adminRequest(t, f, nil, "GET", "/stock-receipts/"+id, nil, 401, nil)
	call("GET", "/stock-receipts/"+defaultItem.ID, nil, 404, nil)

	var detail inventory.ReceiptDetail
	readReceipt := func() {
		t.Helper()
		detail = inventory.ReceiptDetail{}
		call("GET", "/stock-receipts/"+id, nil, 200, &detail)
	}
	readReceipt()
	if detail.SupplierID == nil || *detail.SupplierID != supplier.ID || detail.Invoice == nil || *detail.Invoice != "00042" ||
		detail.BillingDate == nil || *detail.BillingDate != "2026-12-23" || len(detail.Rows) != 1 ||
		detail.Rows[0].LocationID == nil || *detail.Rows[0].LocationID != location.ID ||
		detail.Rows[0].Cost == nil || *detail.Rows[0].Cost != "80.000000" {
		t.Fatalf("receipt did not preserve supplier and location history: %#v", detail)
	}
	var fields settings.Fields
	call("GET", "/settings/fields", nil, 200, &fields)
	setVisibility := func(key string, enabled bool) {
		t.Helper()
		call("PATCH", "/settings/fields", map[string]any{"revision": fields.Revision,
			"changes": []map[string]any{{"key": key, "enabled": enabled}}}, 200, &fields)
	}
	setVisibility("storage_location", false)
	call("GET", locations, nil, 200, &page)
	if len(page.Items) != 0 {
		t.Fatalf("hidden storage locations were returned: %#v", page)
	}
	call("POST", locations, map[string]string{"storage_location_name": "Hidden"}, 422, nil)
	readReceipt()
	if detail.Rows[0].LocationID != nil || detail.Rows[0].LocationName != nil || detail.Rows[0].LocationLabels != nil {
		t.Fatal("hidden location leaked in receipt")
	}
	setVisibility("storage_location", true)
	setVisibility("storage_location_name_sinhala", false)
	call("GET", locations+"?q="+url.QueryEscape(sinhala), nil, 200, &page)
	if len(page.Items) != 0 {
		t.Fatal("hidden Sinhala name was searchable")
	}
	readReceipt()
	if detail.Rows[0].LocationLabels == nil || detail.Rows[0].LocationLabels.Sinhala != nil {
		t.Fatal("receipt exposed the hidden Sinhala location name")
	}
	setVisibility("storage_location_name_sinhala", true)
	readReceipt()
	if detail.Rows[0].LocationID == nil || *detail.Rows[0].LocationID != location.ID ||
		detail.Rows[0].LocationLabels == nil || detail.Rows[0].LocationLabels.Tamil == nil ||
		*detail.Rows[0].LocationLabels.Tamil != tamil {
		t.Fatal("original location was lost after restoring visibility")
	}

	var count int
	if err := f.owner.QueryRow(`SELECT count(*) FROM audit_events WHERE entity_type = 'stock_location'
		AND (changes::text LIKE '%Dry%' OR changes::text LIKE '%Rear%')`).Scan(&count); err != nil || count != 0 {
		t.Fatal("location values leaked into audit")
	}
	if _, err := f.runtime.Exec("UPDATE stock_receipts SET received_at = clock_timestamp()"); err == nil {
		t.Fatal("runtime may not edit a posted receipt")
	}
}
