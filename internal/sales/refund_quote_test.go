package sales

import "testing"

func TestRefundQuoteUsesTheFinalMerchandiseAndTaxResidual(t *testing.T) {
	line := ReturnLine{ID: "line", Quantity: "1.000000", Restock: "1.000000", Disposition: "held"}
	source := lineEntitlement{ID: "line", unit: "piece", sold: "3.000000", original: "1.00", originalTax: "0.02"}
	for _, part := range []struct {
		quantity, remaining, tax, credit, creditedTax string
	}{
		{"3.000000", "1.00", "0.02", "0.34", "0.01"},
		{"2.000000", "0.66", "0.01", "0.34", "0.01"},
		{"1.000000", "0.32", "0.00", "0.32", "0.00"},
	} {
		source.quantity, source.remaining, source.tax = part.quantity, part.remaining, part.tax
		out, err := quoteRefund([]ReturnLine{line}, []lineEntitlement{source})
		if err != nil || out.Amount != part.credit || out.Tax != part.creditedTax {
			t.Fatalf("quote %+v, want %s with tax %s, error %v", out, part.credit, part.creditedTax, err)
		}
	}
}
