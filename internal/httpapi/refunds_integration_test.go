//go:build integration

package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"herathsuperpos/backend/internal/identity"
	"herathsuperpos/backend/internal/reporting"
	"herathsuperpos/backend/internal/sales"
)

func TestSalesHistoryColomboDatesCoverageAndStablePages(t *testing.T) {
	f := testIdentityWithSales(t, map[int64]string{})
	cookie := catalogueSession(t, f)
	product := createStockProduct(t, f, cookie, "history-dates", "piece")
	saleOpening(t, f, cookie, map[string]string{"product_id": product.ID, "received_quantity": "2", "unit_purchase_cost": "80"})
	var customer string
	if err := f.owner.QueryRow(`INSERT INTO customers (customer_name,mobile_number,membership_number)
		VALUES ('Previous Name','0700000000','00022') RETURNING customer_id`).Scan(&customer); err != nil {
		t.Fatal(err)
	}
	var invoices []sales.Receipt
	for range 2 {
		in := saleBody("140.00", []map[string]string{saleItem(product.ID, "1", "140.00")},
			map[string]string{"payment_method": "cash", "payment_amount": "140.00"})
		in["customer_id"] = customer
		var invoice sales.Receipt
		expectSaleResponse(t, submitSale(t, f, cookie, "/api/v1/sales", identity.RequestID(), testOrigin, in), 201, "", &invoice)
		invoices = append(invoices, invoice)
	}
	if _, err := f.owner.Exec(`UPDATE customers SET customer_name='Current Name',mobile_number='0712987654';
		UPDATE sales SET transaction_date_and_time='2026-01-01T18:30:00Z';
		UPDATE sale_payments SET payment_date_and_time='2026-01-02T18:30:00Z'`); err != nil {
		t.Fatal(err)
	}
	type page struct {
		Items   []map[string]any
		Summary map[string]any
		Next    *string `json:"next_cursor"`
	}
	read := func(query string) page {
		t.Helper()
		var out page
		expectSaleResponse(t, readSales(t, f, cookie, "/api/v1/sales?"+query), 200, "", &out)
		return out
	}
	query := "limit=1&date_from=2026-01-02&date_to=2026-01-02&time_from=00%3A00&time_to=00%3A01&q=0712987654"
	first := read(query)
	if len(first.Items) != 1 || first.Next == nil || first.Items[0]["customer_name"] != "Current Name" ||
		first.Summary["total_transactions"] != float64(2) || first.Summary["total_collected"] != "0.00" ||
		first.Summary["outstanding_payments"] != "280.00" {
		t.Fatalf("first page and day: %+v", first)
	}
	last := read(query + "&cursor=" + url.QueryEscape(*first.Next))
	if len(last.Items) != 1 || last.Items[0]["id"] == first.Items[0]["id"] || last.Next != nil || last.Summary["gross_sales"] != "280.00" {
		t.Fatalf("stable next page: %+v", last)
	}
	prior := read("date_to=2026-01-01")
	if len(prior.Items) != 0 || prior.Summary["average_transaction_value"] != nil {
		t.Fatalf("empty period: %+v", prior)
	}
	following := read("date_from=2026-01-03&date_to=2026-01-03")
	if len(following.Items) != 0 || following.Summary["total_collected"] != "280.00" || following.Summary["gross_sales"] != "0.00" {
		t.Fatalf("financial event date: %+v", following)
	}
	var detail struct{ Customer map[string]any }
	expectSaleResponse(t, readSales(t, f, cookie, "/api/v1/sales/"+invoices[0].ID), 200, "", &detail)
	if detail.Customer["membership_number"] != "00022" || detail.Customer["customer_mobile_number"] != "0712987654" {
		t.Fatalf("current customer: %+v", detail)
	}

	// Keep this test repeatable on any date and put one invoice on each side of the store cutoff.
	if _, err := f.owner.Exec(`UPDATE sales SET transaction_date_and_time =
        (date_trunc('day', now() AT TIME ZONE 'Asia/Colombo') AT TIME ZONE 'Asia/Colombo') -
        CASE WHEN transaction_id=$1 THEN interval '1 microsecond' ELSE interval '0' END`, invoices[0].ID); err != nil {
		t.Fatal(err)
	}
	var board reporting.Dashboard
	adminRequest(t, f, cookie, "GET", "/dashboard?panel=sales", nil, 200, &board)
	today := read("limit=1&sale_status=posted&date_from=" + board.BusinessDay + "&date_to=" + board.BusinessDay)
	if board.Sales.Data == nil || string(board.Sales.Data.Transactions) != "1" ||
		string(board.Sales.Data.Revenue) != `"140.00"` || len(today.Items) != 1 ||
		today.Items[0]["id"] != invoices[1].ID || today.Summary["net_sales"] != "140.00" {
		t.Fatalf("Colombo midnight dashboard and sales scope differ: %+v, %+v", board.Sales, today)
	}
}

func readSales(t *testing.T, f identityFixture, cookie *http.Cookie, path string) saleResponse {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	res, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var body json.RawMessage
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return saleResponse{res.StatusCode, res.Header.Get("X-Request-ID"), body}
}

func refundLine(id, q, restock, disposition string) sales.ReturnLine {
	return sales.ReturnLine{ID: id, Quantity: q, Restock: restock, Disposition: disposition}
}

func refundBody(line sales.ReturnLine, legs ...sales.RefundTender) sales.RefundInput {
	return sales.RefundInput{Reason: "Synthetic return inspected", Lines: []sales.ReturnLine{line}, Legs: legs}
}

func TestRefundSplitRecoveryAndFinalUnitRace(t *testing.T) {
	f := testIdentityWithSales(t, map[int64]string{})
	cookie := catalogueSession(t, f)
	p := createStockProduct(t, f, cookie, "refund-race", "piece")
	saleOpening(t, f, cookie, map[string]string{"product_id": p.ID, "received_quantity": "4", "unit_purchase_cost": "80"})
	post := func(path, key string, body any) saleResponse {
		return submitSale(t, f, cookie, path, key, testOrigin, body)
	}
	makeSale := func(q, total, cash, cardRef string) sales.Receipt {
		t.Helper()
		legs := []map[string]string{{"payment_method": "cash", "payment_amount": cash}}
		if cardRef != "" {
			legs = append(legs, map[string]string{"payment_method": "card", "payment_amount": "90.00", "payment_reference": cardRef})
		}
		var rec sales.Receipt
		expectSaleResponse(t, post("/api/v1/sales", identity.RequestID(), saleBody(total, []map[string]string{saleItem(p.ID, q, "140.00")}, legs...)), 201, "", &rec)
		return rec
	}
	split, other := makeSale("2", "280.00", "190.00", "demo:purchase"), makeSale("1", "140.00", "140.00", "")
	var line, cash, card, otherLine, otherCash string
	if err := f.owner.QueryRow(`SELECT (SELECT sale_item_id FROM sale_items WHERE transaction_id=$1),
		(SELECT payment_id FROM sale_payments WHERE transaction_id=$1 AND payment_method='cash'),
		(SELECT payment_id FROM sale_payments WHERE transaction_id=$1 AND payment_method='card'),
		(SELECT sale_item_id FROM sale_items WHERE transaction_id=$2),
		(SELECT payment_id FROM sale_payments WHERE transaction_id=$2)`, split.ID, other.ID).
		Scan(&line, &cash, &card, &otherLine, &otherCash); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/sales/" + split.ID + "/refunds"
	cardLeg := sales.RefundTender{Payment: card, Amount: "90.00", Reference: "demo:return-first", Status: "pending"}
	cashLeg := sales.RefundTender{Payment: cash, Amount: "50.00", Status: "confirmed"}
	body := refundBody(refundLine(line, "1", "0", "damaged"), cardLeg, cashLeg)
	wrong := refundBody(refundLine(otherLine, "1", "0", "held"), cardLeg, cashLeg)
	expectSaleResponse(t, post(path, identity.RequestID(), wrong), 422, "VALIDATION_FAILED", nil)
	wrong = refundBody(body.Lines[0], cardLeg, sales.RefundTender{Payment: otherCash, Amount: "50.00", Status: "confirmed"})
	expectSaleResponse(t, post(path, identity.RequestID(), wrong), 422, "VALIDATION_FAILED", nil)
	var group sales.RefundResult
	expectSaleResponse(t, post(path, identity.RequestID(), body), 201, "", &group)
	if group.Status != "pending" || len(group.Legs) != 2 {
		t.Fatalf("split reservation: %+v", group)
	}
	checkStock := func(want int) {
		t.Helper()
		var n int
		err := f.owner.QueryRow(`SELECT count(*) FROM stock_movements WHERE movement_type='return'`).Scan(&n)
		if err != nil || n != want {
			t.Fatalf("return movements %d, want %d, error %v", n, want, err)
		}
	}
	checkStock(0)
	settle := path + "/" + group.Legs[0].ID + "/settlement"
	expectSaleResponse(t, post(settle, identity.RequestID(), sales.Settlement{Status: "failed"}), 201, "", nil)
	checkStock(0)
	var records struct{ Refunds []map[string]any }
	expectSaleResponse(t, readSales(t, f, cookie, "/api/v1/sales/"+split.ID), 200, "", &records)
	var replaceable bool
	for _, r := range records.Refunds {
		if r["id"] == group.Legs[0].ID {
			replaceable = r["replaceable"] == true
		}
	}
	if !replaceable {
		t.Fatalf("unresolved failed slot missing: %+v", records)
	}
	if _, err := f.owner.Exec(`CREATE FUNCTION break_return() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF NEW.movement_type='return' THEN RAISE EXCEPTION 'forced return rollback'; END IF; RETURN NEW; END; $$;
		CREATE TRIGGER break_return BEFORE INSERT ON stock_movements FOR EACH ROW EXECUTE FUNCTION break_return()`); err != nil {
		t.Fatal(err)
	}
	change := sales.Settlement{Status: "confirmed", Reference: "demo:return-replacement"}
	key := identity.RequestID()
	expectSaleResponse(t, post(settle, key, change), 503, "TEMPORARILY_UNAVAILABLE", nil)
	checkStock(0)
	if _, err := f.owner.Exec(`DROP TRIGGER break_return ON stock_movements`); err != nil {
		t.Fatal(err)
	}
	var resolved sales.RefundResult
	expectSaleResponse(t, post(settle, key, change), 201, "", &resolved)
	if resolved.Group != group.Group || resolved.Status != "confirmed" {
		t.Fatalf("group failed to settle: %+v", resolved)
	}
	expectSaleResponse(t, post(settle, key, change), 200, "", nil)
	expectSaleResponse(t, post(settle, identity.RequestID(), change), 409, "REFUND_STATE_CONFLICT", nil)
	checkStock(1)
	var valid bool
	if err := f.owner.QueryRow(`SELECT (SELECT sum(returned_quantity) FROM refund_items)=1
		AND (SELECT sum(refund_amount) FROM refunds WHERE refund_status='confirmed')=140
		AND EXISTS (SELECT FROM stock_movements WHERE movement_type='return' AND stock_condition='damaged' AND unit_cost=80)`).Scan(&valid); err != nil || !valid {
		t.Fatalf("split amounts and physical allocation: %t, %v", valid, err)
	}
	last := refundBody(refundLine(line, "1", "1", "held"), sales.RefundTender{Payment: cash, Amount: "140.00", Status: "confirmed"})
	results := make(chan saleResponse, 2)
	start := make(chan struct{})
	for range 2 {
		go func() { <-start; results <- post(path, identity.RequestID(), last) }()
	}
	close(start)
	a, b := <-results, <-results
	if a.status > b.status {
		a, b = b, a
	}
	expectSaleResponse(t, a, 201, "", nil)
	expectSaleResponse(t, b, 409, "REFUND_LIMIT_CHANGED", nil)
	checkStock(2)
	reconcileStock(t, f)
	t.Log("T15 and T16: interrupted split, definitively failed leg, replay-safe replacement and one winner for the residual unit")
}
