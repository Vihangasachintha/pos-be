//go:build integration

package httpapi_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"testing"
	"time"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/identity"
	"herathsuperpos/backend/internal/inventory"
	"herathsuperpos/backend/internal/settings"
)

type adjustmentResponse struct {
	ID, Code string
	Current  string `json:"current_quantity"`
	Status   int
}

func postAdjustmentHTTP(t *testing.T, f identityFixture, cookie *http.Cookie, key string, data map[string]string) adjustmentResponse {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), "POST", f.server.URL+"/api/v1/stock-adjustments",
		bytes.NewReader(mustJSON(t, data)))
	if err != nil {
		t.Error(err)
		return adjustmentResponse{}
	}
	req.Header.Set("Origin", testOrigin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	req.AddCookie(cookie)
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Error(err)
		return adjustmentResponse{}
	}
	defer resp.Body.Close()
	result := adjustmentResponse{Status: resp.StatusCode}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Error(err)
	}
	return result
}

func prepareAdjustment(t *testing.T, f identityFixture, cookie *http.Cookie, body map[string]string) map[string]string {
	t.Helper()
	var preview inventory.AdjustmentPreview
	adminRequest(t, f, cookie, "POST", "/stock-adjustments/preview", body, 200, &preview)
	if len(preview.Changes) == 0 {
		t.Fatal("preview did not show changes")
	}
	result := maps.Clone(body)
	result["revision"], result["expected_quantity"] = preview.Revision, preview.Current
	return result
}

func reconcileStock(t *testing.T, f identityFixture) {
	t.Helper()
	var discrepancies int
	err := f.owner.QueryRowContext(t.Context(), `WITH ledger AS (
		SELECT product_id,batch_id,storage_location_id,stock_condition,sum(quantity_change) AS quantity
		FROM stock_movements GROUP BY 1,2,3,4
	) SELECT count(*) FROM ledger FULL JOIN stock_balances USING (product_id,batch_id,storage_location_id,stock_condition)
	WHERE quantity IS DISTINCT FROM on_hand_quantity`).Scan(&discrepancies)
	if err != nil || discrepancies != 0 {
		t.Fatalf("reconciliation got %d discrepancies, %v", discrepancies, err)
	}
}

func TestStockControls(t *testing.T) {
	f := testIdentity(t)
	cookie := catalogueSession(t, f)
	var supplier catalogue.Supplier
	adminRequest(t, f, cookie, "POST", "/suppliers", map[string]string{"company_name": "Inventory fixture"}, 201, &supplier)
	product := createStockProduct(t, f, cookie, "00062", "piece")
	createStockProduct(t, f, cookie, "00063", "kg")
	adminRequest(t, f, cookie, "PATCH", "/products/"+product.ID, map[string]string{
		"revision": product.Revision, "barcode": "0000062",
	}, 200, &product)
	var location inventory.Location
	adminRequest(t, f, cookie, "POST", "/stock-locations", map[string]string{"storage_location_name": "Fixture Warehouse"}, 201, &location)
	for i, data := range [][3]string{{"00001", "10", "80"}, {"00002", "5", "100"}} {
		locationID := inventory.DefaultLocationID
		if i == 1 {
			locationID = location.ID
		}
		body := map[string]any{"kind": "purchase", "supplier_id": supplier.ID, "supplier_invoice_number": data[0],
			"rows": []map[string]string{{"product_id": product.ID, "batch_number": data[0], "received_quantity": data[1],
				"unit_purchase_cost": data[2], "storage_location_id": locationID,
				"expiry_date": time.Now().AddDate(0, 0, i+2).Format(time.DateOnly)}}}
		key := identity.RequestID()
		first := postStockHTTP(t, f, cookie, key, body)
		if second := postStockHTTP(t, f, cookie, key, body); first.Status != 201 || second.Status != 200 || first.ID != second.ID {
			t.Fatalf("receipt replay: %#v / %#v", first, second)
		}
	}
	var page inventory.OverviewPage
	adminRequest(t, f, cookie, "GET", "/inventory?limit=1", nil, 200, &page)
	if *page.Summary.Products != 2 || *page.Summary.Out != 1 || *page.Summary.Near != 2 ||
		*page.Summary.CarryingValue != "1300.00" || *page.Summary.RetailValue != "2100.00" || page.Next == nil {
		t.Fatalf("inventory totals do not cover the entire filtered set: %+v", page)
	}
	var next inventory.OverviewPage
	adminRequest(t, f, cookie, "GET", "/inventory?limit=1&cursor="+*page.Next, nil, 200, &next)
	if len(next.Items) != 1 || next.Items[0].ID == page.Items[0].ID || *next.Summary.CarryingValue != "1300.00" {
		t.Fatal("inventory cursor repeated the first SKU or changed the filtered total")
	}
	var details inventory.OverviewDetails
	query := "?supplier_id=" + supplier.ID + "&q=00062"
	adminRequest(t, f, cookie, "GET", "/inventory/"+product.ID+query, nil, 200, &details)
	if len(details.Batches) != 2 || *details.Product.Physical != "15.000000" || *details.Product.Average != "86.666667" {
		t.Fatalf("wrong scoped stock: %+v", details)
	}
	var batch string
	for _, row := range details.Batches {
		if row.Number != nil && *row.Number == "00001" {
			batch = row.ID
		}
	}
	if batch == "" {
		t.Fatal("first lot missing")
	}
	values := url.Values{"q": {"00001"}, "supplier_id": {supplier.ID}}
	adminRequest(t, f, cookie, "GET", "/inventory?"+values.Encode(), nil, 200, &page)
	if *page.Summary.Products != 1 || *page.Summary.CarryingValue != "800.00" {
		t.Fatal("batch and supplier filters must precede aggregation")
	}
	read := func(path string) inventory.OverviewPage {
		t.Helper()
		var result inventory.OverviewPage
		adminRequest(t, f, cookie, "GET", path, nil, 200, &result)
		return result
	}
	locationQuery := "/inventory?q=0000062&location_id=" + location.ID
	if result := read(locationQuery); len(result.Items) != 1 || *result.Items[0].Physical != "5.000000" ||
		*result.Items[0].Barcode != "0000062" || *result.Summary.CarryingValue != "500.00" {
		t.Fatal("barcode or location filter did not retain leading zeros or scope the stock")
	}
	var fields settings.Fields
	toggleLocation := func(enabled bool) {
		t.Helper()
		adminRequest(t, f, cookie, "GET", "/settings/fields", nil, 200, &fields)
		adminRequest(t, f, cookie, "PATCH", "/settings/fields", map[string]any{"revision": fields.Revision,
			"changes": []map[string]any{{"key": "storage_location", "enabled": enabled}}}, 200, &fields)
	}
	toggleLocation(false)
	if result := read(locationQuery); len(result.Items) != 1 || *result.Items[0].Physical != "15.000000" {
		t.Fatal("hidden location incorrectly filtered historical balances")
	}
	details = inventory.OverviewDetails{}
	adminRequest(t, f, cookie, "GET", "/inventory/"+product.ID, nil, 200, &details)
	for _, b := range details.Batches {
		if len(b.Buckets) != 1 || b.Buckets[0].Location != nil || b.Buckets[0].Labels != nil {
			t.Fatal("hidden location was exposed in drill-down")
		}
	}
	toggleLocation(true)
	base := map[string]string{"kind": "damage", "batch_id": batch, "condition": "saleable", "quantity": "2", "reason": "Torn packaging"}
	body := prepareAdjustment(t, f, cookie, base)
	key := identity.RequestID()
	if got := postAdjustmentHTTP(t, f, cookie, key, body); got.Status != 201 {
		t.Fatalf("damage: %+v", got)
	} else if replay := postAdjustmentHTTP(t, f, cookie, key, body); replay.Status != 200 || replay.ID != got.ID {
		t.Fatalf("damage replay: %+v", replay)
	}
	other := maps.Clone(body)
	other["reason"] = "Changed reason"
	if got := postAdjustmentHTTP(t, f, cookie, key, other); got.Status != 409 {
		t.Fatalf("key conflict: %+v", got)
	}
	dispose := map[string]string{"kind": "dispose", "batch_id": batch, "condition": "damaged", "quantity": "1",
		"reason": "Disposal", "notes": "Synthetic disposal log"}
	disposalBody := prepareAdjustment(t, f, cookie, dispose)
	disposal := postAdjustmentHTTP(t, f, cookie, identity.RequestID(), disposalBody)
	if disposal.Status != 201 {
		t.Fatalf("disposal: %+v", disposal)
	}
	adminRequest(t, f, cookie, "GET", "/inventory/"+product.ID+"?batch_id="+batch, nil, 200, &details)
	if *details.Product.Physical != "9.000000" || *details.Product.Available != "8.000000" ||
		*details.Product.Damaged != "1.000000" {
		t.Fatal("expected nine physical, eight available and one damaged")
	}
	var ledger inventory.MovementPage
	adminRequest(t, f, cookie, "GET", "/stock-movements?type=loss&reference="+disposal.ID, nil, 200, &ledger)
	if len(ledger.Items) != 1 || *ledger.Items[0].Change != "-1.000000" || ledger.Items[0].Actor == nil {
		t.Fatalf("disposal movement missing traceable quantities or actor: %+v", ledger)
	}
	base = map[string]string{"kind": "count", "batch_id": batch, "condition": "saleable", "reason": "Counted"}
	adminRequest(t, f, cookie, "POST", "/stock-adjustments/preview", base, 422, nil)
	base["quantity"] = "7"
	first := prepareAdjustment(t, f, cookie, base)
	base["quantity"] = "6"
	second := prepareAdjustment(t, f, cookie, base)
	results := make(chan adjustmentResponse, 2)
	for _, req := range []map[string]string{first, second} {
		go func() { results <- postAdjustmentHTTP(t, f, cookie, identity.RequestID(), req) }()
	}
	a, b := <-results, <-results
	if a.Status != 201 {
		a, b = b, a
	}
	if a.Status != 201 || b.Status != 409 || b.Code != "stale_stock_quantity" || b.Current == "" {
		t.Fatalf("concurrent counts: %+v / %+v", a, b)
	}
	offset := prepareAdjustment(t, f, cookie, map[string]string{"kind": "offset", "original_movement_id": ledger.Items[0].ID,
		"reason": "Reverse documented disposal"})
	if got := postAdjustmentHTTP(t, f, cookie, identity.RequestID(), offset); got.Status != 201 {
		t.Fatalf("offset: %+v", got)
	}
	if got := postAdjustmentHTTP(t, f, cookie, identity.RequestID(), offset); got.Status != 409 {
		t.Fatalf("second offset: %+v", got)
	}
	hold := prepareAdjustment(t, f, cookie, map[string]string{"kind": "hold", "batch_id": batch, "condition": "saleable",
		"quantity": "1", "reason": "Inspection pending"})
	if _, err := f.owner.ExecContext(t.Context(), `
		CREATE FUNCTION fail_held_move() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.movement_type = 'adjustment' AND NEW.stock_condition = 'held' THEN
				RAISE EXCEPTION 'synthetic failure after first movement';
			END IF;
			RETURN NEW;
		END $$;
		CREATE TRIGGER fail_held_move BEFORE INSERT ON stock_movements FOR EACH ROW EXECUTE FUNCTION fail_held_move()`); err != nil {
		t.Fatal(err)
	}
	holdKey := identity.RequestID()
	if got := postAdjustmentHTTP(t, f, cookie, holdKey, hold); got.Status != 503 {
		t.Fatalf("forced hold failure: %+v", got)
	}
	reconcileStock(t, f)
	if _, err := f.owner.ExecContext(t.Context(), "DROP TRIGGER fail_held_move ON stock_movements"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		go func() { results <- postAdjustmentHTTP(t, f, cookie, holdKey, hold) }()
	}
	a, b = <-results, <-results
	if a.Status != 201 {
		a, b = b, a
	}
	if a.Status != 201 || b.Status != 200 || a.ID != b.ID {
		t.Fatalf("hold rollback and concurrent replay: %+v / %+v", a, b)
	}
	reconcileStock(t, f)
}

func TestInventoryIssueAndReturn(t *testing.T) {
	f := testIdentity(t)
	cookie := catalogueSession(t, f)
	product := createStockProduct(t, f, cookie, "00064", "piece")
	zone, _ := time.LoadLocation("Asia/Colombo")
	midnight := time.Now().In(zone).AddDate(0, 0, 1)
	midnight = time.Date(midnight.Year(), midnight.Month(), midnight.Day(), 0, 0, 0, 0, zone)
	body := map[string]any{"kind": "opening", "verification_reference": "Counted fixture", "rows": []map[string]string{
		{"product_id": product.ID, "batch_number": "UNDATED", "received_quantity": "3", "unit_purchase_cost": "90"},
		{"product_id": product.ID, "batch_number": "DATED", "expiry_date": midnight.Format(time.DateOnly), "received_quantity": "2", "unit_purchase_cost": "80"},
	}}
	if got := postStockHTTP(t, f, cookie, identity.RequestID(), body); got.Status != 201 {
		t.Fatalf("issue setup: %+v", got)
	}
	var actor string
	if err := f.owner.QueryRow("SELECT admin_id FROM admin_accounts LIMIT 1").Scan(&actor); err != nil {
		t.Fatal(err)
	}
	service := inventory.New(f.runtime)
	ctx := t.Context()
	sale := identity.RequestID()
	begin := func() *sql.Tx {
		t.Helper()
		tx, err := f.runtime.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tx.Rollback() })
		return tx
	}
	lines := []inventory.IssueRequest{{ProductID: product.ID, Quantity: "4"}}
	tx := begin()
	out, err := service.Issue(ctx, tx, actor, identity.RequestID(), sale, midnight, lines)
	if !errors.Is(err, inventory.ErrInsufficientStock) {
		t.Fatalf("expiry at Colombo midnight: %+v, %v", out, err)
	}
	tx.Rollback()
	tx = begin()
	out, err = service.Issue(ctx, tx, actor, identity.RequestID(), sale, midnight.Add(-time.Second), lines)
	if err != nil || len(out) != 2 || out[0].Quantity != "2.000000" || out[0].UnitCost != "80.000000" || out[1].UnitCost != "90.000000" {
		t.Fatalf("FEFO issue: %+v, %v", out, err)
	}
	tx.Rollback()
	tx = begin()
	out, err = service.Issue(ctx, tx, actor, identity.RequestID(), sale, midnight.Add(-time.Second), lines)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	check := inventory.ReturnRequest{OriginalMovementID: out[0].Movements[0].MovementID, SaleID: sale, SaleLineID: out[0].LineID,
		Quantity: "2", Condition: "saleable", Inspected: true}
	refund := identity.RequestID()
	tx = begin()
	if _, err := service.Return(ctx, tx, actor, identity.RequestID(), refund, midnight, []inventory.ReturnRequest{check}); err == nil {
		t.Fatal("expired lot admitted to saleable stock")
	}
	tx.Rollback()
	check.Condition = "held"
	tx = begin()
	result, err := service.Return(ctx, tx, actor, identity.RequestID(), refund, midnight, []inventory.ReturnRequest{check})
	if err != nil || len(result) != 1 || result[0].UnitCost != "80.000000" {
		t.Fatalf("original returned cost: %+v, %v", result, err)
	}
	tx.Rollback()
	tx = begin()
	if _, err := service.Return(ctx, tx, actor, identity.RequestID(), refund, midnight, []inventory.ReturnRequest{check}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	tx = begin()
	if _, err := service.Return(ctx, tx, actor, identity.RequestID(), identity.RequestID(), midnight, []inventory.ReturnRequest{check}); !errors.Is(err, inventory.ErrLedgerConflict) {
		t.Fatalf("returned quantity exceeded eligibility: %v", err)
	}
	tx.Rollback()
	reconcileStock(t, f)

	calendar := createStockProduct(t, f, cookie, "00065", "piece")
	boundary := midnight.AddDate(0, 0, 29)
	input := map[string]any{"kind": "opening", "verification_reference": "Calendar counts", "rows": []map[string]string{
		{"product_id": calendar.ID, "batch_number": "Today", "expiry_date": midnight.Format(time.DateOnly), "received_quantity": "1", "unit_purchase_cost": "1"},
		{"product_id": calendar.ID, "batch_number": "Tomorrow", "expiry_date": midnight.Format(time.DateOnly), "received_quantity": "2", "unit_purchase_cost": "1"},
		{"product_id": calendar.ID, "batch_number": "Last warning day", "expiry_date": boundary.Format(time.DateOnly), "received_quantity": "3", "unit_purchase_cost": "1"},
		{"product_id": calendar.ID, "batch_number": "Beyond warning", "expiry_date": boundary.AddDate(0, 0, 1).Format(time.DateOnly), "received_quantity": "4", "unit_purchase_cost": "1"},
		{"product_id": calendar.ID, "batch_number": "No expiry", "received_quantity": "5", "unit_purchase_cost": "1"},
	}}
	if got := postStockHTTP(t, f, cookie, identity.RequestID(), input); got.Status != 201 {
		t.Fatalf("calendar setup: %+v", got)
	}
	// Receipt posting rejects an already-expired batch. Age this synthetic fact
	// to today so the read uses the real database clock without changing host time.
	if _, err := f.owner.ExecContext(ctx, `UPDATE stock_batches SET expiry_date = (now() AT TIME ZONE 'Asia/Colombo')::date
		WHERE product_id = $1 AND batch_number = 'Today'`, calendar.ID); err != nil {
		t.Fatal(err)
	}
	var alternate inventory.Location
	adminRequest(t, f, cookie, "POST", "/stock-locations", map[string]string{"storage_location_name": "Returns Counter"}, 201, &alternate)
	sale = identity.RequestID()
	tx = begin()
	out, err = service.Issue(ctx, tx, actor, identity.RequestID(), sale, time.Time{}, []inventory.IssueRequest{
		{ProductID: calendar.ID, Quantity: "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	tx = begin()
	_, err = service.Return(ctx, tx, actor, identity.RequestID(), identity.RequestID(), time.Time{}, []inventory.ReturnRequest{
		{OriginalMovementID: out[0].Movements[0].MovementID, SaleID: sale, SaleLineID: out[0].LineID,
			Quantity: "1", Condition: "saleable", LocationID: alternate.ID, Inspected: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var page inventory.OverviewPage
	adminRequest(t, f, cookie, "GET", "/inventory?q=00065", nil, 200, &page)
	if *page.Summary.Products != 1 || *page.Summary.Near != 2 || *page.Summary.Expired != 1 ||
		*page.Items[0].Available != "14.000000" || *page.Items[0].Nearest != midnight.Format(time.DateOnly) {
		t.Fatal("expiry warning boundary, expired quantity or nearest expiry mismatch")
	}
	batch := out[0].BatchID
	var details inventory.OverviewDetails
	adminRequest(t, f, cookie, "GET", "/inventory/"+calendar.ID+"?batch_id="+batch, nil, 200, &details)
	if len(details.Batches) != 1 || len(details.Batches[0].Buckets) != 2 {
		t.Fatal("near-expiry batch should expose its two distinct locations")
	}
	var settingsFields settings.Fields
	adminRequest(t, f, cookie, "GET", "/settings/fields", nil, 200, &settingsFields)
	adminRequest(t, f, cookie, "PATCH", "/settings/fields", map[string]any{"revision": settingsFields.Revision,
		"changes": []map[string]any{{"key": "storage_location", "enabled": false}}}, 200, &settingsFields)
	details = inventory.OverviewDetails{}
	adminRequest(t, f, cookie, "GET", "/inventory/"+calendar.ID+"?batch_id="+batch, nil, 200, &details)
	if len(details.Batches) != 1 || len(details.Batches[0].Buckets) != 1 ||
		*details.Batches[0].Buckets[0].Quantity != "2.000000" {
		t.Fatal("hidden locations should collapse to one combined saleable bucket")
	}
	adminRequest(t, f, cookie, "POST", "/stock-adjustments/preview",
		map[string]string{"kind": "count", "batch_id": batch, "condition": "saleable", "quantity": "1", "reason": "Count"}, 409, nil)
	zero := createStockProduct(t, f, cookie, "00066", "kg")
	page = inventory.OverviewPage{}
	adminRequest(t, f, cookie, "GET", "/inventory?q=00066", nil, 200, &page)
	if len(page.Items) != 1 || page.Items[0].ID != zero.ID || page.Items[0].Nearest != nil ||
		page.Items[0].Average != nil || *page.Items[0].Status != "out" {
		t.Fatal("zero stock should be visible without average cost or expiry")
	}
	reconcileStock(t, f)
}
