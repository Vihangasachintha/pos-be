//go:build integration

package httpapi_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/expenses"
	"herathsuperpos/backend/internal/identity"
	"herathsuperpos/backend/internal/inventory"
	"herathsuperpos/backend/internal/reporting"
)

func TestDashboardReconcilesFilteredListsAndRecoversAPanel(t *testing.T) {
	f := testIdentity(t)
	cookie := catalogueSession(t, f)
	read := func(query string) reporting.Dashboard {
		t.Helper()
		var dashboard reporting.Dashboard
		adminRequest(t, f, cookie, "GET", "/dashboard"+query, nil, 200, &dashboard)
		return dashboard
	}

	adminRequest(t, f, nil, "GET", "/dashboard", nil, 401, nil)
	for _, query := range []string{"?x=sales", "?panel=x", "?panel=sales&panel=stock", "?panel="} {
		adminRequest(t, f, cookie, "GET", "/dashboard"+query, nil, 400, nil)
	}
	empty := read("")
	if empty.Sales.Data == nil || empty.Stock.Data == nil || empty.Catalogue.Data == nil || empty.Expenses.Data == nil {
		t.Fatalf("empty database returned failed panels: %+v %+v %+v %+v", *empty.Sales, *empty.Stock, *empty.Catalogue, *empty.Expenses)
	}
	if string(empty.Sales.Data.Revenue) != `"0.00"` || string(empty.Sales.Data.Transactions) != "0" ||
		*empty.Expenses.Data.Daily != "0.00" || *empty.Stock.Data.NearProducts != 0 ||
		*empty.Catalogue.Data.Products != 0 || *empty.Catalogue.Data.Categories != 0 || *empty.Catalogue.Data.Suppliers != 0 ||
		len(empty.Sales.Data.Recent)+len(empty.Stock.Data.Restocking)+len(empty.Stock.Data.Expiring)+len(empty.Expenses.Data.Upcoming) != 0 {
		t.Fatalf("empty results: %+v", empty)
	}
	day := empty.BusinessDay
	var sales struct{ Summary map[string]any }
	adminRequest(t, f, cookie, "GET", "/sales?date_from="+day+"&date_to="+day+"&sale_status=posted", nil, 200, &sales)
	if average, ok := sales.Summary["average_transaction_value"]; !ok || average != nil {
		t.Fatalf("empty average: %#v", sales.Summary)
	}

	if _, err := f.owner.Exec(`INSERT INTO categories (category_name_english) VALUES ('Food'),('Household');
        INSERT INTO suppliers (supplier_name,supplier_status) VALUES ('Active','active'),('Historic','inactive')`); err != nil {
		t.Fatal(err)
	}
	active, zero, lastDay := identity.RequestID(), identity.RequestID(), identity.RequestID()
	if _, err := f.owner.Exec(`INSERT INTO products (product_id,sku,product_name_english,unit_of_measure,unit_selling_price,minimum_stock_quantity,product_status)
        VALUES ($1,'M10-A','Synthetic cartons','piece',350,5,'active'),($2,'M10-B','Zero stock','piece',1,1,'active'),
        ($3,'M10-C','Outside warning','piece',2,0,'active')`, active, zero, lastDay); err != nil {
		t.Fatal(err)
	}

	today, err := time.Parse(time.DateOnly, day)
	if err != nil {
		t.Fatal(err)
	}
	tomorrow := today.AddDate(0, 0, 1).Format(time.DateOnly)
	boundary := today.AddDate(0, 0, 2).Format(time.DateOnly)
	later := today.AddDate(0, 0, 3).Format(time.DateOnly)
	m09Preferences(t, f, cookie, map[string]any{"expiry_warning_days": 2, "expense_warning_days": 2})
	saleOpening(t, f, cookie,
		map[string]string{"product_id": active, "batch_number": "A1", "received_quantity": "2", "unit_purchase_cost": "80", "expiry_date": tomorrow},
		map[string]string{"product_id": active, "batch_number": "A2", "received_quantity": "2", "unit_purchase_cost": "80", "expiry_date": boundary},
		map[string]string{"product_id": lastDay, "batch_number": "C1", "received_quantity": "1", "unit_purchase_cost": "1", "expiry_date": later},
		map[string]string{"product_id": lastDay, "batch_number": "C2", "received_quantity": "1", "unit_purchase_cost": "1"})

	postBill := func(description, due string) expenses.Expense {
		t.Helper()
		var bill expenses.Expense
		data := map[string]any{"expense_description": description, "expense_amount": "1200.50", "expense_date": day, "due_date": due}
		expectSaleResponse(t, m09Write(t, f, cookie, "POST", "/expenses", identity.RequestID(), data), 201, "", &bill)
		return bill
	}
	bill := postBill("Due tomorrow", tomorrow)
	postBill("Overdue", today.AddDate(0, 0, -1).Format(time.DateOnly))
	postBill("Last warning day", boundary)
	postBill("Outside warning", later)

	board := read("")
	if board.Stock.Data == nil || board.Expenses.Data == nil || board.Catalogue.Data == nil {
		t.Fatalf("populated snapshot failed: %+v %+v %+v", *board.Stock, *board.Expenses, *board.Catalogue)
	}
	var products catalogue.ProductPage
	var categories catalogue.DirectoryPage
	var suppliers catalogue.Page
	adminRequest(t, f, cookie, "GET", "/products?limit=1", nil, 200, &products)
	adminRequest(t, f, cookie, "GET", "/categories?limit=1", nil, 200, &categories)
	adminRequest(t, f, cookie, "GET", "/suppliers?status=active&limit=1", nil, 200, &suppliers)
	if products.Next == nil || categories.Next == nil || products.Total != 3 || categories.Total != 2 || suppliers.Total != 1 ||
		*board.Catalogue.Data.Products != products.Total || *board.Catalogue.Data.Categories != categories.Total ||
		*board.Catalogue.Data.Suppliers != suppliers.Total {
		t.Fatal("catalogue cards disagree with full filtered totals")
	}

	var near, low inventory.OverviewPage
	adminRequest(t, f, cookie, "GET", "/inventory?expiry_status=near&limit=1", nil, 200, &near)
	adminRequest(t, f, cookie, "GET", "/inventory?stock_status=low&limit=1", nil, 200, &low)
	expiring := board.Stock.Data.Expiring
	if *board.Stock.Data.NearProducts != int(*near.Summary.Products) || *near.Summary.Products != 1 || *near.Summary.Near != 2 ||
		*near.WarningDays != 2 || len(expiring) != 2 || expiring[0].Batch == expiring[1].Batch ||
		expiring[0].Product != active || expiring[1].Product != active || *expiring[1].Days != 2 ||
		*low.Summary.Low != 1 || len(board.Stock.Data.Restocking) != 1 || low.Items[0].ID != board.Stock.Data.Restocking[0].ID {
		t.Fatalf("stock drill-down mismatch: %+v, %+v, %+v", board.Stock.Data, near, low)
	}
	for _, row := range expiring {
		var lot inventory.OverviewDetails
		adminRequest(t, f, cookie, "GET", "/inventory/"+row.Product+"?expiry_status=near&batch_id="+row.Batch, nil, 200, &lot)
		if len(lot.Batches) != 1 || lot.Batches[0].ID != row.Batch || *lot.Batches[0].Remaining != *row.Remaining {
			t.Fatalf("batch drill-down mismatch: %+v", lot)
		}
	}

	var spending, upcoming, overdue expenses.Page
	adminRequest(t, f, cookie, "GET", "/expenses?from="+day+"&to="+day+"&limit=1", nil, 200, &spending)
	adminRequest(t, f, cookie, "GET", "/expenses?due_status=upcoming&limit=1", nil, 200, &upcoming)
	adminRequest(t, f, cookie, "GET", "/expenses?due_status=overdue", nil, 200, &overdue)
	if spending.Next == "" || upcoming.Next == "" || *spending.Summary.Total != "4802.00" ||
		*board.Expenses.Data.Daily != *spending.Summary.Total || *board.Expenses.Data.DueSoon != *upcoming.Summary.Count ||
		*board.Expenses.Data.Overdue != *overdue.Summary.Count || *upcoming.Summary.Count != 2 || *overdue.Summary.Count != 1 ||
		upcoming.Items[0].ID != bill.ID || board.Expenses.Data.Upcoming[0].ID != bill.ID {
		t.Fatalf("expense drill-down mismatch: %+v, %+v, %+v", spending, upcoming, overdue)
	}
	var next expenses.Page
	adminRequest(t, f, cookie, "GET", "/expenses?due_status=upcoming&limit=1&cursor="+upcoming.Next, nil, 200, &next)
	if len(next.Items) != 1 || next.Items[0].ID != board.Expenses.Data.Upcoming[1].ID || *next.Summary.Count != 2 {
		t.Fatalf("upcoming pagination changed totals or order: %+v", next)
	}
	expectSaleResponse(t, m09Write(t, f, cookie, "PATCH", "/expenses/"+bill.ID, identity.RequestID(), map[string]any{
		"revision": bill.Revision, "payment_status": "paid", "paid_at": time.Now().UTC().Format(time.RFC3339),
	}), 200, "", nil)
	paid := read("?panel=expenses")
	if paid.Sales != nil || paid.Stock != nil || paid.Catalogue != nil ||
		*paid.Expenses.Data.Daily != "4802.00" || *paid.Expenses.Data.DueSoon != 1 || *paid.Expenses.Data.Overdue != 1 {
		t.Fatalf("payment altered spend, overdue or another panel: %+v", paid)
	}

	// Change the effective expiry date across the Colombo midnight boundary.
	if _, err := f.owner.Exec(`UPDATE stock_batches SET expiry_date=$1::date WHERE product_id=$2`, day, active); err != nil {
		t.Fatal(err)
	}
	stock := read("?panel=stock")
	if *stock.Stock.Data.NearProducts != 0 || len(stock.Stock.Data.Expiring) != 0 || len(stock.Stock.Data.Restocking) != 0 {
		t.Fatalf("expired stock entered a dashboard list: %+v", stock.Stock.Data)
	}

	// Force one PostgreSQL statement error. The other panels still use the original snapshot.
	if _, err := f.owner.Exec(`ALTER TABLE categories RENAME TO m10_unavailable_categories`); err != nil {
		t.Fatal(err)
	}
	partial := read("")
	if partial.Catalogue.Data != nil || partial.Catalogue.Error != "unavailable" || partial.RequestID == "" ||
		partial.Sales.Data == nil || partial.Stock.Data == nil || partial.Expenses.Data == nil {
		t.Fatalf("partial failure escaped its panel: %+v", partial)
	}
	if _, err := f.owner.Exec(`ALTER TABLE m10_unavailable_categories RENAME TO categories`); err != nil {
		t.Fatal(err)
	}
	restored := read("?panel=catalogue")
	if restored.Catalogue.Data == nil || *restored.Catalogue.Data.Categories != 2 || restored.Expenses != nil ||
		restored.AsOf.Before(partial.AsOf) {
		t.Fatalf("panel retry failed: %+v", restored)
	}

	// A dashboard-specific visibility switch doesn't alter the originating reports.
	if _, err := f.owner.Exec(`UPDATE field_settings SET enabled=false WHERE field_key IN
        ('daily_expenses','total_categories','product_name','remaining_quantity','expense_amount')`); err != nil {
		t.Fatal(err)
	}
	hidden := read("")
	raw, err := json.Marshal(hidden)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"daily_expenses", "total_categories", "product_name", "remaining_quantity", "expense_amount"} {
		if strings.Contains(string(raw), `"`+field+`":`) {
			t.Fatalf("hidden dashboard field returned: %s", field)
		}
	}
	if hidden.Expenses.Data == nil || *hidden.Expenses.Data.DueSoon != 1 {
		t.Fatal("a hidden display field changed deadlines")
	}
}
