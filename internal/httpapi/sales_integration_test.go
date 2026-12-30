//go:build integration

package httpapi_test

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"herathsuperpos/backend/internal/identity"
	"herathsuperpos/backend/internal/reporting"
	"herathsuperpos/backend/internal/sales"
)

type saleResponse struct {
	status int
	trace  string
	body   []byte
}

func submitSale(t *testing.T, f identityFixture, cookie *http.Cookie, path, key, origin string, body any) saleResponse {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), "POST", f.server.URL+path, bytes.NewReader(mustJSON(t, body)))
	if err != nil {
		t.Error(err)
		return saleResponse{}
	}
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Error(err)
		return saleResponse{}
	}
	defer resp.Body.Close()
	trace := resp.Header.Get("X-Request-ID")
	if trace == "" || trace == key || resp.Header.Get("Cache-Control") != "no-store" {
		t.Error("missing safe response headers")
	}
	var result json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Error(err)
	}
	return saleResponse{resp.StatusCode, trace, result}
}

func expectSaleResponse(t *testing.T, out saleResponse, status int, code string, body any) {
	t.Helper()
	if out.status != status {
		t.Fatalf("HTTP %d, want %d: %s", out.status, status, out.body)
	}
	if status >= 400 {
		var e struct {
			Code  string
			Trace string `json:"request_id"`
		}
		if json.Unmarshal(out.body, &e) != nil || e.Code != code || e.Trace != out.trace {
			t.Fatalf("expected %s: %s", code, out.body)
		}
	} else if body != nil && json.Unmarshal(out.body, body) != nil {
		t.Fatalf("invalid response: %s", out.body)
	}
}

func saleOpening(t *testing.T, f identityFixture, cookie *http.Cookie, rows ...map[string]string) {
	t.Helper()
	if got := postStockHTTP(t, f, cookie, identity.RequestID(), map[string]any{
		"kind": "opening", "verification_reference": "M07 verified synthetic count", "rows": rows,
	}); got.Status != 201 {
		t.Fatalf("sale stock setup: %+v", got)
	}
}

func saleItem(id, quantity, price string) map[string]string {
	return map[string]string{"product_id": id, "quantity": quantity, "expected_unit_billing_price": price}
}

func saleBody(total string, items []map[string]string, payments ...map[string]string) map[string]any {
	if payments == nil {
		payments = []map[string]string{}
	}
	return map[string]any{"customer_id": nil, "expected_grand_total": total, "items": items, "payments": payments}
}

func TestSplitSaleReplayAndSnapshots(t *testing.T) {
	f := testIdentityWithSales(t, map[int64]string{})
	cookie := catalogueSession(t, f)
	var fixture struct {
		Sale struct {
			Key      string `json:"operation_key"`
			Request  map[string]any
			Expected struct {
				Response sales.Receipt
				Stock    []string `json:"stock_after_sale"`
			}
		}
	}
	data, err := os.ReadFile("../../fixtures/m01/synthetic.json")
	if err != nil || json.Unmarshal(data, &fixture) != nil {
		t.Fatal("missing worked basket fixture")
	}
	item := fixture.Sale.Request["items"].([]any)
	carton := item[0].(map[string]any)["product_id"].(string)
	produce := item[1].(map[string]any)["product_id"].(string)
	if _, err := f.owner.Exec(`INSERT INTO products (product_id,sku,barcode,product_name_english,unit_of_measure,unit_selling_price,offer_rate,product_status)
		VALUES ($1,'000101','0000000000101','Original cartons','piece',350,10,'active'),
		($2,'000102','0000000000102','Produce','kg',400,0,'active')`, carton, produce); err != nil {
		t.Fatal(err)
	}
	saleOpening(t, f, cookie,
		map[string]string{"product_id": carton, "received_quantity": "10", "unit_purchase_cost": "80"},
		map[string]string{"product_id": produce, "received_quantity": "3", "unit_purchase_cost": "100"})
	post := func(methodCookie *http.Cookie, key string, body any) saleResponse {
		return submitSale(t, f, methodCookie, "/api/v1/sales", key, testOrigin, body)
	}
	in, key := fixture.Sale.Request, fixture.Sale.Key
	expectSaleResponse(t, post(nil, key, in), 401, "AUTHENTICATION_REQUIRED", nil)
	expectSaleResponse(t, submitSale(t, f, cookie, "/api/v1/sales", key, "https://unrelated.example.invalid", in), 403, "FORBIDDEN", nil)
	expectSaleResponse(t, post(cookie, "", in), 400, "INVALID_REQUEST", nil)
	// Discard the first response. The persisted sale is recovered only with the original key.
	expectSaleResponse(t, post(cookie, key, in), 201, "", nil)
	if _, err := f.owner.Exec(`UPDATE products SET sku='REPLACEMENT',barcode='NEW',product_name_english='Changed',unit_selling_price=500 WHERE product_id=$1`, carton); err != nil {
		t.Fatal(err)
	}
	var got sales.Receipt
	expectSaleResponse(t, post(cookie, key, in), 200, "", &got)
	want := fixture.Sale.Expected.Response
	if !sales.UUID.MatchString(got.ID) || got.Invoice == "" || !strings.HasSuffix(got.Time.Format(time.RFC3339), "+05:30") {
		t.Fatalf("invalid receipt identity: %+v", got)
	}
	want.ID, want.Invoice, want.Time = got.ID, got.Invoice, got.Time
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("worked basket got %+v, want %+v", got, want)
	}
	in["expected_grand_total"] = "930.01"
	expectSaleResponse(t, post(cookie, key, in), 409, "IDEMPOTENCY_CONFLICT", nil)
	in["expected_grand_total"] = "930.00"
	expectSaleResponse(t, post(cookie, identity.RequestID(), in), 409, "PRICE_CHANGED", nil)
	password := rand.Text()
	if err := identity.AddAdmin(t.Context(), f.owner, "other.sales", "Other Admin", password, false); err != nil {
		t.Fatal(err)
	}
	other := f.request(t, "POST", "/sessions", testOrigin, nil, map[string]string{"username": "other.sales", "password": password}, 201).Cookie
	expectSaleResponse(t, post(other, key, in), 409, "IDEMPOTENCY_CONFLICT", nil)
	f.request(t, "DELETE", "/sessions/current", testOrigin, other, nil, 204)
	expectSaleResponse(t, post(other, key, in), 401, "AUTHENTICATION_REQUIRED", nil)
	var evidence bool
	if err := f.owner.QueryRow(`SELECT (SELECT count(*) FROM sales)=1 AND (SELECT count(*) FROM sale_payments WHERE payment_status='confirmed')=2
		AND (SELECT sum(payment_amount) FROM sale_payments)=930 AND (SELECT count(*) FROM stock_movements WHERE movement_type='sale')=2
		AND (SELECT array_agg(on_hand_quantity::text ORDER BY product_id) FROM stock_balances)=$2::text[]
		AND EXISTS (SELECT FROM sale_items WHERE transaction_id=$1 AND sku='000101' AND barcode='0000000000101'
		AND product_name='Original cartons' AND quantity=2 AND unit_selling_price=350 AND unit_billing_price=315
		AND unit_cost_at_sale=80 AND discount_amount=70 AND line_total=630)
		AND EXISTS (SELECT FROM sales WHERE transaction_id=$1 AND customer_id IS NULL AND sale_status='posted')`,
		got.ID, fixture.Sale.Expected.Stock).Scan(&evidence); err != nil || !evidence {
		t.Fatalf("sale facts: %t, %v", evidence, err)
	}
	if _, err := f.runtime.Exec(`UPDATE sale_items SET unit_cost_at_sale=0 WHERE transaction_id=$1`, got.ID); err == nil {
		t.Fatal("runtime rewrote as-sold facts")
	}
	reconcileStock(t, f)
	path := "/api/v1/sales/" + got.ID
	expectSaleResponse(t, readSales(t, f, nil, path), 401, "AUTHENTICATION_REQUIRED", nil)
	var detail struct {
		Invoice  map[string]any
		Items    []map[string]any
		Payments []map[string]any
		Customer *map[string]any
	}
	expectSaleResponse(t, readSales(t, f, cookie, path), 200, "", &detail)
	if detail.Customer != nil || detail.Invoice["grand_total"] != "930.00" || len(detail.Items) != 2 ||
		detail.Items[0]["barcode"] != "0000000000101" || detail.Items[0]["unit_billing_price"] != "315.00" ||
		detail.Items[0]["unit_cost_at_sale"] != "80.000000" || len(detail.Payments) != 2 {
		t.Fatalf("history snapshot: %+v", detail)
	}
	type history struct {
		Items   []map[string]any
		Summary map[string]any
	}
	for _, query := range []string{got.Invoice, "Original cartons", "Produce", "0000000000101", "0000000000102",
		fixture.Sale.Request["payments"].([]any)[1].(map[string]any)["payment_reference"].(string)} {
		var result history
		expectSaleResponse(t, readSales(t, f, cookie, "/api/v1/sales?q="+url.QueryEscape(query)+"&limit=1&payment_method=card&payment_status=paid&total_min=930.00&total_max=930.00&discount_applied=yes"), 200, "", &result)
		if len(result.Items) != 1 || result.Items[0]["id"] != got.ID || result.Items[0]["item_count"] != float64(2) ||
			result.Items[0]["payment_method"] != "split" || result.Summary["total_collected"] != "930.00" ||
			result.Summary["total_transactions"] != float64(1) || result.Summary["total_discounts"] != "70.00" {
			t.Fatalf("matching sale by %s: %+v", query, result)
		}
	}
	if _, err := f.owner.Exec(`UPDATE field_settings SET enabled=false WHERE field_key IN ('barcode','payment_reference')`); err != nil {
		t.Fatal(err)
	}
	var hidden history
	expectSaleResponse(t, readSales(t, f, cookie, "/api/v1/sales?q=0000000000101"), 200, "", &hidden)
	if len(hidden.Items) != 0 {
		t.Fatalf("hidden barcode matched: %+v", hidden)
	}
	if _, err := f.owner.Exec(`UPDATE field_settings SET enabled=true WHERE field_key IN ('barcode','payment_reference')`); err != nil {
		t.Fatal(err)
	}
	var cash string
	for _, p := range detail.Payments {
		if p["payment_method"] == "cash" {
			cash = p["id"].(string)
		}
	}
	line := refundLine(detail.Items[0]["id"].(string), "1", "1", "held")
	var quote sales.RefundQuote
	expectSaleResponse(t, submitSale(t, f, cookie, path+"/refund-preview", "", testOrigin, map[string]any{"lines": []sales.ReturnLine{line}}), 200, "", &quote)
	if quote.Amount != "315.00" {
		t.Fatalf("as-sold quote: %+v", quote)
	}
	body := refundBody(line, sales.RefundTender{Payment: cash, Amount: "315.00", Status: "confirmed"})
	refKey := identity.RequestID()
	var first, replay sales.RefundResult
	expectSaleResponse(t, submitSale(t, f, cookie, path+"/refunds", refKey, testOrigin, body), 201, "", &first)
	expectSaleResponse(t, submitSale(t, f, cookie, path+"/refunds", refKey, testOrigin, body), 200, "", &replay)
	if !reflect.DeepEqual(first, replay) || first.Status != "confirmed" {
		t.Fatalf("refund replay: %+v %+v", first, replay)
	}
	body.Lines[0].Quantity = "2"
	expectSaleResponse(t, submitSale(t, f, cookie, path+"/refunds", refKey, testOrigin, body), 409, "IDEMPOTENCY_CONFLICT", nil)
	expectSaleResponse(t, submitSale(t, f, cookie, path+"/refunds", identity.RequestID(), testOrigin, body), 409, "REFUND_LIMIT_CHANGED", nil)
	var result history
	date := got.Time.Format(time.DateOnly)
	expectSaleResponse(t, readSales(t, f, cookie, "/api/v1/sales?date_from="+date+"&date_to="+date), 200, "", &result)
	if len(result.Items) != 1 || result.Items[0]["payment_status"] != "paid" || result.Items[0]["refund_status"] != "partial" ||
		result.Items[0]["grand_total"] != "930.00" || result.Summary["gross_sales"] != "1000.00" ||
		result.Summary["total_discounts"] != "70.00" || result.Summary["net_sales"] != "615.00" ||
		result.Summary["total_collected"] != "615.00" || result.Summary["average_transaction_value"] != "930.00" ||
		result.Summary["gross_profit"] != "460.00" {
		t.Fatalf("credit reconciliation: %+v", result)
	}
	var board reporting.Dashboard
	adminRequest(t, f, cookie, "GET", "/dashboard?panel=sales", nil, 200, &board)
	if board.Sales.Data == nil || string(board.Sales.Data.Revenue) != `"615.00"` ||
		string(board.Sales.Data.Transactions) != "1" || len(board.Sales.Data.Recent) != 1 {
		t.Fatalf("dashboard disagrees with the split-sale and credit reconciliation: %+v", board.Sales)
	}
	var recent map[string]any
	if err := json.Unmarshal(board.Sales.Data.Recent[0], &recent); err != nil ||
		recent["payment_method"] != "split" || recent["grand_total"] != "930.00" {
		t.Fatalf("dashboard lost the original invoice total or split tender: %v, %v", recent, err)
	}

	if err := f.owner.QueryRow(`SELECT count(*)=1 AND min(quantity_change)=1 AND min(unit_cost)=80
		FROM stock_movements WHERE movement_type='return'`).Scan(&evidence); err != nil || !evidence {
		t.Fatalf("refund stock and historical cost: %t %v", evidence, err)
	}
	reconcileStock(t, f)
	t.Log("T04, T08, T09 and T14: immutable invoice, one searchable split sale, paid status after a LKR 315.00 credit, retained LKR 615.00")
}

func TestSaleLastUnitAndAtomicRollback(t *testing.T) {
	f := testIdentityWithSales(t, map[int64]string{})
	cookie := catalogueSession(t, f)
	p := createStockProduct(t, f, cookie, "sale-race", "piece")
	saleOpening(t, f, cookie, map[string]string{"product_id": p.ID, "received_quantity": "1", "unit_purchase_cost": "80"})
	in := saleBody("140.00", []map[string]string{saleItem(p.ID, "1", "140.00")},
		map[string]string{"payment_method": "cash", "payment_amount": "140.00"})
	post := func(key string, body any) saleResponse {
		return submitSale(t, f, cookie, "/api/v1/sales", key, testOrigin, body)
	}
	checkEffects := func(want, wantBalance int) {
		t.Helper()
		var count, items, payments, issues, commands, audits, balance int
		err := f.owner.QueryRow(`SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM sale_items),(SELECT count(*) FROM sale_payments),
			(SELECT count(*) FROM stock_movements WHERE movement_type='sale'),(SELECT count(*) FROM command_receipts WHERE operation='post_sale'),
			(SELECT count(*) FROM audit_events WHERE action IN ('stock_issued','sale_posted')),(SELECT sum(on_hand_quantity)::int FROM stock_balances)`).
			Scan(&count, &items, &payments, &issues, &commands, &audits, &balance)
		if err != nil || count != want || items != want || payments != want || issues != want || commands != want || audits != 2*want || balance != wantBalance {
			t.Fatalf("atomic effects: sales %d, items %d, payments %d, issues %d, commands %d, audits %d, balance %d, error %v", count, items, payments, issues, commands, audits, balance, err)
		}
	}
	rollbackKey := identity.RequestID()
	for _, table := range []string{"sales", "sale_payments", "command_receipts"} {
		operation := "INSERT"
		if table == "command_receipts" {
			operation = "UPDATE"
		}
		if _, err := f.owner.Exec(`CREATE FUNCTION fail_sale_fixture() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN RAISE EXCEPTION 'synthetic posting failure'; END $$; CREATE TRIGGER fail_sale_fixture BEFORE ` + operation + ` ON ` + table + `
			FOR EACH ROW EXECUTE FUNCTION fail_sale_fixture()`); err != nil {
			t.Fatal(err)
		}
		expectSaleResponse(t, post(rollbackKey, in), 503, "TEMPORARILY_UNAVAILABLE", nil)
		checkEffects(0, 1)
		if _, err := f.owner.Exec(`DROP FUNCTION fail_sale_fixture() CASCADE`); err != nil {
			t.Fatal(err)
		}
	}
	expectSaleResponse(t, post(rollbackKey, in), 201, "", nil)
	checkEffects(1, 0)
	raceProduct := createStockProduct(t, f, cookie, "sale-final", "piece")
	saleOpening(t, f, cookie, map[string]string{"product_id": raceProduct.ID, "received_quantity": "1", "unit_purchase_cost": "80"})
	in["items"] = []map[string]string{saleItem(raceProduct.ID, "1", "140.00")}
	keys := [2]string{identity.RequestID(), identity.RequestID()}
	type result struct {
		key      string
		response saleResponse
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for _, key := range keys {
		go func() { <-start; results <- result{key, post(key, in)} }()
	}
	close(start)
	var winner result
	for range keys {
		res := <-results
		if res.response.status == 201 {
			winner = res
		} else {
			expectSaleResponse(t, res.response, 409, "INSUFFICIENT_STOCK", nil)
		}
	}
	if winner.key == "" {
		t.Fatal("no sale won the final unit")
	}
	checkEffects(2, 0)
	var receipt, replay sales.Receipt
	expectSaleResponse(t, winner.response, 201, "", &receipt)
	expectSaleResponse(t, post(winner.key, in), 200, "", &replay)
	if !reflect.DeepEqual(receipt, replay) {
		t.Fatal("winner did not replay exactly")
	}
	reconcileStock(t, f)
	t.Log("T07: two buyers for the final unit left one invoice, one payment and one issue; three forced failures rolled back all effects")
}

func TestSaleCollectionsAndLegacyAdapter(t *testing.T) {
	const productID = "00000000-0000-4000-8000-000000000010"
	f := testIdentityWithSales(t, map[int64]string{1: productID})
	cookie := catalogueSession(t, f)
	var customer string
	if _, err := f.owner.Exec(`INSERT INTO products (product_id,sku,barcode,product_name_english,unit_of_measure,unit_selling_price,product_status)
		VALUES ($1,'000101','0000000000101','Legacy cartons','piece',350,'active')`, productID); err != nil {
		t.Fatal(err)
	}
	if err := f.owner.QueryRow(`INSERT INTO customers (customer_name,mobile_number,membership_number)
		VALUES ('Example','0712345678','0001') RETURNING customer_id`).Scan(&customer); err != nil {
		t.Fatal(err)
	}
	if _, err := f.owner.Exec(`INSERT INTO customers (mobile_number, membership_number) VALUES ('0712345678','0002')`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.owner.Exec(`INSERT INTO customers (membership_number) VALUES ('0001')`); err == nil {
		t.Fatal("duplicate membership accepted")
	}
	if _, err := f.owner.Exec(`INSERT INTO customers (membership_number) VALUES (' ')`); err == nil {
		t.Fatal("blank membership accepted")
	}
	saleOpening(t, f, cookie, map[string]string{"product_id": productID, "received_quantity": "10", "unit_purchase_cost": "80"})
	post := func(path, key string, body any) saleResponse {
		return submitSale(t, f, cookie, path, key, testOrigin, body)
	}
	var fixture struct {
		Request  map[string]any
		Expected struct {
			Invoice  string `json:"invoice_number"`
			Subtotal string
			Discount string `json:"discount_amount"`
			Total    string `json:"total_amount"`
			Barcode  string
		}
	}
	data, err := os.ReadFile("../../fixtures/m01/legacy-sale.json")
	if err != nil || json.Unmarshal(data, &fixture) != nil {
		t.Fatal("missing legacy fixture")
	}
	legacyKey := identity.RequestID()
	var legacy, legacyReplay sales.LegacyReceipt
	// Two identical submissions share the durable command, including the legacy response.
	responses := make(chan saleResponse, 2)
	start := make(chan struct{})
	for range 2 {
		go func() { <-start; responses <- post("/api/sales", legacyKey, fixture.Request) }()
	}
	close(start)
	a, b := <-responses, <-responses
	if a.status == 200 {
		a, b = b, a
	}
	expectSaleResponse(t, a, 201, "", &legacy)
	expectSaleResponse(t, b, 200, "", &legacyReplay)
	if !reflect.DeepEqual(legacy, legacyReplay) || legacy.Invoice != fixture.Expected.Invoice || legacy.Subtotal != fixture.Expected.Subtotal ||
		legacy.Discount != fixture.Expected.Discount || legacy.Total != fixture.Expected.Total || len(legacy.Items) != 1 ||
		legacy.Items[0].ProductID != 1 || legacy.Items[0].Quantity != 2 || *legacy.Items[0].Product.Barcode != fixture.Expected.Barcode {
		t.Fatalf("unexpected legacy receipt: %+v", legacy)
	}
	fixture.Request["items"] = []map[string]any{{"product_id": 1, "quantity": 0.750}}
	rejection := post("/api/sales", identity.RequestID(), fixture.Request)
	expectSaleResponse(t, rejection, 422, "VALIDATION_FAILED", nil)
	var legacyError struct {
		Success *bool
		Message string
	}
	if json.Unmarshal(rejection.body, &legacyError) != nil || legacyError.Success == nil || *legacyError.Success || legacyError.Message == "" {
		t.Fatalf("legacy validation envelope: %s", rejection.body)
	}
	fixture.Request["items"] = []map[string]any{{"product_id": 2, "quantity": 1}}
	expectSaleResponse(t, post("/api/sales", identity.RequestID(), fixture.Request), 422, "VALIDATION_FAILED", nil)
	fixture.Request["items"] = []map[string]any{{"product_id": 1, "quantity": 1}}
	fixture.Request["payment_method"] = "card"
	expectSaleResponse(t, post("/api/sales", identity.RequestID(), fixture.Request), 422, "VALIDATION_FAILED", nil)
	var balance string
	if err := f.owner.QueryRow(`SELECT on_hand_quantity::text FROM stock_balances WHERE product_id=$1`, productID).Scan(&balance); err != nil || balance != "8.000000" {
		t.Fatalf("legacy sale changed stock to %s: %v", balance, err)
	}
	var sale sales.Receipt
	in := saleBody("340.00", []map[string]string{saleItem(productID, "1", "350.00")},
		map[string]string{"payment_method": "qr", "payment_reference": "provider:pending1", "payment_leg_status": "pending", "payment_amount": "40.00"})
	in["customer_id"], in["invoice_discount"], in["loyalty_discount"], in["loyalty_points_earned"] = customer, "4.00", "6.00", 12
	expectSaleResponse(t, post("/api/v1/sales", identity.RequestID(), in), 201, "", &sale)
	if sale.Confirmed != "0.00" || sale.Due != "340.00" || sale.Status != "unpaid" {
		t.Fatalf("pending counted as paid: %+v", sale)
	}
	path := "/api/v1/sales/" + sale.ID + "/payments"
	var payment, replay sales.PaymentReceipt
	confirm := map[string]string{"payment_method": "qr", "payment_reference": "provider:pending1", "payment_amount": "40.00"}
	key := identity.RequestID()
	expectSaleResponse(t, post(path, key, confirm), 201, "", &payment)
	if payment.Due != "300.00" || payment.Status != "partial" || payment.LegStatus != "confirmed" {
		t.Fatalf("payment: %+v", payment)
	}
	expectSaleResponse(t, post(path, identity.RequestID(), confirm), 409, "PAYMENT_REFERENCE_CONFLICT", nil)
	var second sales.Receipt
	secondBody := saleBody("350.00", []map[string]string{saleItem(productID, "1", "350.00")})
	expectSaleResponse(t, post("/api/v1/sales", identity.RequestID(), secondBody), 201, "", &second)
	otherPath := "/api/v1/sales/" + second.ID + "/payments"
	expectSaleResponse(t, post(otherPath, key, confirm), 409, "IDEMPOTENCY_CONFLICT", nil)
	expectSaleResponse(t, post(otherPath, identity.RequestID(), confirm), 409, "PAYMENT_REFERENCE_CONFLICT", nil)
	secondBody["payments"] = []map[string]string{confirm}
	expectSaleResponse(t, post("/api/v1/sales", identity.RequestID(), secondBody), 409, "PAYMENT_REFERENCE_CONFLICT", nil)
	failing := map[string]string{"payment_method": "card", "payment_reference": "provider:pending2", "payment_amount": "50.00", "payment_leg_status": "pending"}
	var pending, failed sales.PaymentReceipt
	expectSaleResponse(t, post(path, identity.RequestID(), failing), 201, "", &pending)
	failing["payment_leg_status"] = "failed"
	expectSaleResponse(t, post(path, identity.RequestID(), failing), 201, "", &failed)
	if pending.ID != failed.ID || pending.Due != failed.Due || failed.LegStatus != "failed" {
		t.Fatalf("failure resolution: %+v %+v", pending, failed)
	}
	responses = make(chan saleResponse, 2)
	start = make(chan struct{})
	for range 2 {
		go func() {
			<-start
			responses <- post(path, identity.RequestID(), map[string]string{"payment_method": "cash", "payment_amount": "300.00"})
		}()
	}
	close(start)
	a, b = <-responses, <-responses
	if a.status != 201 {
		a, b = b, a
	}
	expectSaleResponse(t, a, 201, "", nil)
	expectSaleResponse(t, b, 409, "BALANCE_CHANGED", nil)
	expectSaleResponse(t, post(path, key, confirm), 200, "", &replay)
	if !reflect.DeepEqual(payment, replay) {
		t.Fatalf("later payment changed the original command response: %+v %+v", payment, replay)
	}
	var valid bool
	if err := f.owner.QueryRow(`SELECT (SELECT count(*) FROM sales)=3 AND (SELECT count(*) FROM sale_items)=3
		AND (SELECT count(*) FROM stock_movements WHERE movement_type='sale')=3
		AND (SELECT sum(payment_amount) FROM sale_payments WHERE transaction_id=$1 AND payment_status='confirmed')=340
		AND EXISTS (SELECT FROM sales WHERE transaction_id=$1 AND payment_status='paid' AND customer_id=$2 AND loyalty_points_earned=12)
		AND NOT EXISTS (SELECT FROM audit_events WHERE changes::text LIKE '%pending1%')`, sale.ID, customer).
		Scan(&valid); err != nil || !valid {
		t.Fatalf("collection facts: %t, %v", valid, err)
	}
	reconcileStock(t, f)
}

func TestSaleSplitsAcrossBatchesAndLocations(t *testing.T) {
	f := testIdentityWithSales(t, map[int64]string{})
	cookie := catalogueSession(t, f)
	const id = "00000000-0000-4000-8000-000000000025"
	if _, err := f.owner.Exec(`INSERT INTO products (product_id,sku,product_name_english,unit_of_measure,unit_selling_price,offer_rate,product_status)
		VALUES ($1,'sale-weight','Weighted fixture','kg',0.05,20,'active')`, id); err != nil {
		t.Fatal(err)
	}
	zone := time.FixedZone("Asia/Colombo", 5*3600+30*60)
	future := time.Now().In(zone).AddDate(0, 0, 2).Format(time.DateOnly)
	saleOpening(t, f, cookie,
		map[string]string{"product_id": id, "batch_number": "NEAR", "received_quantity": "0.25", "unit_purchase_cost": "80", "expiry_date": future},
		map[string]string{"product_id": id, "batch_number": "UNDATED", "received_quantity": "0.25", "unit_purchase_cost": "100"},
		map[string]string{"product_id": id, "batch_number": "EXPIRED", "received_quantity": "1", "unit_purchase_cost": "75"})
	// Create a second historical balance bucket for the same batch and age the
	// excluded lot in the isolated fixture. Receipt posting creates new batches.
	if _, err := f.owner.Exec(`UPDATE stock_batches SET expiry_date = (now() AT TIME ZONE 'Asia/Colombo')::date WHERE batch_number='EXPIRED';
		WITH location AS (INSERT INTO stock_locations (storage_location_name,location_status) VALUES ('Annex','active') RETURNING storage_location_id),
		balance AS (INSERT INTO stock_balances (product_id,batch_id,storage_location_id,stock_condition,on_hand_quantity,updated_at)
			SELECT product_id,batch_id,storage_location_id,'saleable',0.25,now() FROM stock_batches CROSS JOIN location WHERE batch_number='UNDATED'
			RETURNING product_id,batch_id,storage_location_id)
		INSERT INTO stock_movements (movement_date_and_time,movement_type,product_id,batch_id,storage_location_id,
			stock_condition,quantity_before,quantity_change,quantity_after,unit_cost,reference_number,reason,admin_id)
		SELECT now(),'adjustment',product_id,batch_id,storage_location_id,'saleable',0,0.25,0.25,100,'fixture:annex','Fixture count',
			(SELECT admin_id FROM admin_accounts LIMIT 1) FROM balance`); err != nil {
		t.Fatal(err)
	}
	in := saleBody("0.02", []map[string]string{saleItem(id, "0.750", "0.04")})
	in["invoice_discount"] = "0.01"
	var out sales.Receipt
	expectSaleResponse(t, submitSale(t, f, cookie, "/api/v1/sales", identity.RequestID(), testOrigin, in), 201, "", &out)
	var valid bool
	if err := f.owner.QueryRow(`SELECT (SELECT count(*) FROM sale_items WHERE transaction_id=$1)=2
		AND (SELECT count(*) FROM stock_movements WHERE movement_type='sale')=3
		AND (SELECT count(*) FROM sale_items s WHERE (SELECT sum(-m.quantity_change) FROM stock_movements m
			WHERE m.reference_number='sale:'||s.transaction_id||':'||s.sale_item_id AND m.batch_id=s.batch_id AND m.unit_cost=s.unit_cost_at_sale)=s.quantity)=2
		AND (SELECT sum(line_total) FROM sale_items WHERE transaction_id=$1)=0.02
		AND (SELECT sum(discount_amount) FROM sale_items WHERE transaction_id=$1)=0.02
		AND (SELECT sum(on_hand_quantity) FROM stock_balances JOIN stock_batches USING (batch_id,product_id) WHERE batch_number='EXPIRED')=1`,
		out.ID).Scan(&valid); err != nil || !valid || out.Subtotal != "0.04" || out.Discount != "0.02" {
		t.Fatalf("split allocation: %+v, %v, %v", out, valid, err)
	}
	reconcileStock(t, f)
}
