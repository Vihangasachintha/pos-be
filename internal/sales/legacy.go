package sales

import (
	"math/big"
	"time"

	"herathsuperpos/backend/internal/inventory"
)

type LegacyReceipt struct {
	ID       int64        `json:"id"`
	Invoice  string       `json:"invoice_number"`
	Created  time.Time    `json:"created_at"`
	Updated  time.Time    `json:"updated_at"`
	Method   string       `json:"payment_method"`
	Subtotal string       `json:"subtotal"`
	Discount string       `json:"discount_amount"`
	Total    string       `json:"total_amount"`
	Items    []LegacyItem `json:"sale_items"`
}

type LegacyItem struct {
	ID            int64         `json:"id"`
	SaleID        int64         `json:"sale_id"`
	ProductID     int64         `json:"product_id"`
	Quantity      int64         `json:"quantity"`
	Created       time.Time     `json:"created_at"`
	Updated       time.Time     `json:"updated_at"`
	PurchasePrice string        `json:"purchase_price"`
	SellingPrice  string        `json:"selling_price"`
	Total         string        `json:"line_total"`
	Product       LegacyProduct `json:"product"`
}

type LegacyProduct struct {
	ID      int64   `json:"id"`
	Name    string  `json:"name"`
	SKU     string  `json:"sku"`
	Barcode *string `json:"barcode"`
}

func legacyReceipt(number int64, sale Receipt, method string, items []Item, lines []pricedLine, allocations []inventory.IssueAllocation) *LegacyReceipt {
	out := &LegacyReceipt{ID: number, Invoice: sale.Invoice, Created: sale.Time, Updated: sale.Time, Method: method,
		Subtotal: sale.Subtotal, Discount: sale.Discount, Total: sale.Total, Items: make([]LegacyItem, len(items))}
	for i, line := range lines {
		// Legacy clients expect one record per product and a unit cost in cents.
		// The underlying invoice and ledger retain each exact batch cost.
		var cost big.Int
		for len(allocations) > 0 && allocations[0].RequestIndex == i {
			split := allocations[0]
			cost.Add(&cost, new(big.Int).Mul(big.NewInt(scaled(split.UnitCost, 6)), big.NewInt(scaled(split.Quantity, 6))))
			allocations = allocations[1:]
		}
		divisor := big.NewInt(line.quantity)
		divisor.Mul(divisor, big.NewInt(10_000))
		cost.Add(&cost, new(big.Int).Quo(divisor, big.NewInt(2)))
		cost.Quo(&cost, divisor)
		productID := items[i].LegacyID
		out.Items[i] = LegacyItem{ID: (number-1)*MaxItems + int64(i) + 1, SaleID: number, ProductID: productID,
			Created: sale.Time, Updated: sale.Time, Quantity: line.quantity / quantityScale, PurchasePrice: amount(cost.Int64()),
			SellingPrice: line.listPrice, Total: amount(line.list), Product: LegacyProduct{productID, line.name, line.sku, line.barcode}}
	}
	return out
}
