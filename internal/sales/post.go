package sales

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/inventory"
)

var colombo = time.FixedZone("Asia/Colombo", 5*3600+30*60)

type product struct {
	id, sku, name, unit, status, listPrice, billedPrice string
	barcode                                             *string
}

type Posted struct {
	Receipt Receipt        `json:"receipt"`
	Legacy  *LegacyReceipt `json:"legacy,omitempty"`
}

func (s Service) Post(ctx context.Context, actor, trace, key string, in Input) (Posted, bool, error) {
	in, err := normalizeInput(in)
	if err != nil {
		return Posted{}, false, err
	}
	return database.RunCommand(ctx, s.db, "post_sale", actor, key, in, func(tx *sql.Tx, id string) (Posted, string, error) {
		out, err := s.post(ctx, tx, actor, trace, id, in)
		return out, id, err
	})
}

func (s Service) post(ctx context.Context, tx *sql.Tx, actor, trace, id string, in Input) (Posted, error) {
	var out Posted
	if in.Customer != "" {
		var found bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM customers WHERE customer_id = $1)`, in.Customer).Scan(&found); err != nil {
			return out, err
		}
		if !found {
			return out, database.ErrNotFound
		}
	}
	items := slices.Clone(in.Items)
	if in.LegacyMethod != "" {
		for i := range items {
			items[i].ProductID = s.legacy[items[i].LegacyID]
			if items[i].ProductID == "" {
				return out, ErrLegacyID
			}
		}
	}
	products, err := lockProducts(ctx, tx, actor, items)
	if err != nil {
		return out, err
	}
	lines, issue, err := priceLines(items, products)
	if err != nil {
		return out, err
	}
	invoiceDiscount, loyaltyDiscount := scaled(in.InvoiceDiscount, 2), scaled(in.LoyaltyDiscount, 2)
	basket, err := priceBasket(lines, invoiceDiscount, loyaltyDiscount, 0, 0)
	if err != nil {
		return out, err
	}
	if in.ExpectedTotal != "" && scaled(in.ExpectedTotal, 2) != basket.total {
		return out, ErrPriceChanged
	}
	if in.LegacyMethod != "" && basket.total > 0 {
		in.Payments = []Payment{{Method: in.LegacyMethod, Reference: in.LegacyReference, Amount: amount(basket.total), Status: "confirmed"}}
	}
	var confirmed, recorded int64
	for _, payment := range in.Payments {
		value := scaled(payment.Amount, 2)
		if value > basket.total-recorded {
			return out, ErrBalance
		}
		recorded += value
		if payment.Status == "confirmed" {
			confirmed += value
		}
	}
	at := s.now().UTC().Truncate(time.Microsecond)
	allocations, err := s.inventory.Issue(ctx, tx, actor, trace, id, at, issue)
	if err != nil {
		return out, err
	}
	var number int64
	if err := tx.QueryRowContext(ctx, `SELECT nextval('sale_invoice_number_seq')`).Scan(&number); err != nil {
		return out, err
	}
	receipt := Receipt{
		ID: id, Invoice: fmt.Sprintf("INV-%04d", number), Time: at.In(colombo), Currency: "LKR",
		Subtotal: amount(basket.subtotal), Discount: amount(basket.discount), Tax: amount(basket.tax),
		Charges: amount(basket.charges), Total: amount(basket.total), Confirmed: amount(confirmed),
		Due: amount(basket.total - confirmed), Status: paymentStatus(basket.total, confirmed),
	}
	if err := database.ExpectOne(tx.ExecContext(ctx, `INSERT INTO sales (transaction_id,invoice_number,transaction_date_and_time,
		customer_id,sale_status,payment_status,subtotal,item_discount_total,invoice_discount,loyalty_discount,total_discount,
		taxable_amount,tax_amount,additional_charges,grand_total,loyalty_points_earned,loyalty_points_redeemed)
		VALUES ($1,$2,$3,nullif($4,'')::uuid,'posted',$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		id, receipt.Invoice, at, in.Customer, receipt.Status, receipt.Subtotal, amount(basket.itemDiscount), in.InvoiceDiscount,
		in.LoyaltyDiscount, receipt.Discount, amount(basket.taxable), receipt.Tax, receipt.Charges, receipt.Total,
		in.PointsEarned, in.PointsRedeemed)); err != nil {
		return out, err
	}
	if err := writeItems(ctx, tx, id, lines, allocations, basket); err != nil {
		return out, err
	}
	for _, payment := range in.Payments {
		if _, err := insertPayment(ctx, tx, id, "", at, payment); err != nil {
			return out, err
		}
	}
	if err := database.Audit(ctx, tx, trace, "sale_posted", &actor, "sale", &id); err != nil {
		return out, err
	}
	out.Receipt = receipt
	if in.LegacyMethod != "" {
		out.Legacy = legacyReceipt(number, receipt, in.LegacyMethod, items, lines, allocations)
	}
	return out, nil
}

func lockProducts(ctx context.Context, tx *sql.Tx, actor string, items []Item) (map[string]product, error) {
	products := make(map[string]product)
	for _, item := range items {
		products[item.ProductID] = product{}
	}
	ids := slices.Sorted(maps.Keys(products))
	rows, err := tx.QueryContext(ctx, `SELECT p.product_id,p.sku,p.barcode,
		coalesce(CASE WHEN a.preferred_language = 'en' AND l.english_enabled THEN p.product_name_english
			WHEN a.preferred_language = 'si' AND l.sinhala_enabled THEN p.product_name_sinhala
			WHEN a.preferred_language = 'ta' AND l.tamil_enabled THEN p.product_name_tamil END,
			CASE l.default_language WHEN 'si' THEN p.product_name_sinhala WHEN 'ta' THEN p.product_name_tamil ELSE p.product_name_english END,
			p.product_name_english,p.product_name_sinhala,p.product_name_tamil),
		p.unit_of_measure,p.product_status,p.unit_selling_price::text,p.offer_rate::text
		FROM products p CROSS JOIN language_settings l JOIN admin_accounts a ON a.admin_id = $2
		WHERE p.product_id = ANY($1::text[]::uuid[]) ORDER BY p.product_id FOR UPDATE OF p`, ids, actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := 0
	for rows.Next() {
		var p product
		var offer string
		if err := rows.Scan(&p.id, &p.sku, &p.barcode, &p.name, &p.unit, &p.status, &p.listPrice, &offer); err != nil {
			return nil, err
		}
		if p.status != "active" {
			return nil, ErrInactive
		}
		p.billedPrice, err = catalogue.BillingPrice(p.listPrice, offer)
		if err != nil {
			return nil, err
		}
		products[p.id] = p
		found++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if found != len(ids) {
		return nil, database.ErrNotFound
	}
	return products, nil
}

func priceLines(items []Item, products map[string]product) ([]pricedLine, []inventory.IssueRequest, error) {
	lines := make([]pricedLine, len(items))
	issue := make([]inventory.IssueRequest, len(items))
	for i, item := range items {
		p := products[item.ProductID]
		if err := catalogue.ValidateQuantity(p.unit, item.Quantity, "quantity", false); err != nil {
			return nil, nil, err
		}
		if item.ExpectedPrice != "" && item.ExpectedPrice != p.billedPrice {
			return nil, nil, ErrPriceChanged
		}
		quantity := scaled(item.Quantity, 6)
		list, err := extension(scaled(p.listPrice, 2), quantity)
		if err != nil {
			return nil, nil, err
		}
		billed, err := extension(scaled(p.billedPrice, 2), quantity)
		if err != nil {
			return nil, nil, err
		}
		lines[i] = pricedLine{product: p, quantity: quantity, list: list, billed: billed}
		issue[i] = inventory.IssueRequest{ProductID: p.id, Quantity: item.Quantity}
	}
	return lines, issue, nil
}

type saleItemSnapshot struct {
	ID          string  `json:"sale_item_id"`
	Product     string  `json:"product_id"`
	Batch       string  `json:"batch_id"`
	SKU         string  `json:"sku"`
	Barcode     *string `json:"barcode"`
	Name        string  `json:"product_name"`
	Unit        string  `json:"unit_of_measure"`
	Quantity    string  `json:"quantity"`
	ListPrice   string  `json:"unit_selling_price"`
	BilledPrice string  `json:"unit_billing_price"`
	UnitCost    string  `json:"unit_cost_at_sale"`
	Discount    string  `json:"discount_amount"`
	Tax         string  `json:"tax_amount"`
	Total       string  `json:"line_total"`
}

func writeItems(ctx context.Context, tx *sql.Tx, id string, lines []pricedLine, allocations []inventory.IssueAllocation, basket totals) error {
	net := make([]int64, len(lines))
	for i, line := range lines {
		net[i] = line.billed - line.invoiceDiscount - line.loyaltyDiscount
	}
	lineTaxes := distribute(basket.tax, net, basket.subtotal-basket.discount)
	snapshots := make([]saleItemSnapshot, 0, len(allocations))
	for i, line := range lines {
		var splits []inventory.IssueAllocation
		for len(allocations) > 0 && allocations[0].RequestIndex == i {
			splits = append(splits, allocations[0])
			allocations = allocations[1:]
		}
		quantities := make([]int64, len(splits))
		for j, split := range splits {
			quantities[j] = scaled(split.Quantity, 6)
		}
		billed := distribute(line.billed, quantities, line.quantity)
		offers := distribute(line.list-line.billed, quantities, line.quantity)
		discounts := distribute(line.invoiceDiscount+line.loyaltyDiscount, billed, line.billed)
		remaining := make([]int64, len(splits))
		for j := range splits {
			remaining[j] = billed[j] - discounts[j]
		}
		taxes := distribute(lineTaxes[i], remaining, net[i])
		for j, split := range splits {
			snapshots = append(snapshots, saleItemSnapshot{
				ID: split.LineID, Product: line.id, Batch: split.BatchID, SKU: line.sku, Barcode: line.barcode,
				Name: line.name, Unit: line.unit, Quantity: split.Quantity, ListPrice: line.listPrice,
				BilledPrice: line.billedPrice, UnitCost: split.UnitCost, Discount: amount(offers[j] + discounts[j]),
				Tax: amount(taxes[j]), Total: amount(remaining[j] + taxes[j]),
			})
		}
	}
	payload, err := json.Marshal(snapshots)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO sale_items (sale_item_id,transaction_id,product_id,batch_id,
		sku,barcode,product_name,unit_of_measure,quantity,unit_selling_price,unit_billing_price,unit_cost_at_sale,
		discount_amount,tax_amount,line_total)
		SELECT sale_item_id,$1,product_id,batch_id,sku,barcode,product_name,unit_of_measure,quantity,unit_selling_price,
			unit_billing_price,unit_cost_at_sale,discount_amount,tax_amount,line_total
		FROM jsonb_to_recordset($2::jsonb) AS fact(sale_item_id uuid,product_id uuid,batch_id uuid,sku text,barcode text,
			product_name text,unit_of_measure text,quantity numeric,unit_selling_price numeric,unit_billing_price numeric,
			unit_cost_at_sale numeric,discount_amount numeric,tax_amount numeric,line_total numeric)`, id, payload)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != int64(len(snapshots)) {
		return fmt.Errorf("inserted %d of %d sale item snapshots", count, len(snapshots))
	}
	return nil
}
