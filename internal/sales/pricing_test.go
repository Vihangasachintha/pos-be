package sales

import (
	"slices"
	"testing"
)

func TestSalePricingRounding(t *testing.T) {
	list, err := extension(35_000, 2_000_000)
	if err != nil || list != 70_000 {
		t.Fatalf("carton list extension: %d, %v", list, err)
	}
	billed, err := extension(31_500, 2_000_000)
	if err != nil || billed != 63_000 {
		t.Fatalf("carton billed extension: %d, %v", billed, err)
	}
	weighted, err := extension(5, 500_000)
	if err != nil || weighted != 3 {
		t.Fatalf("half cent rounded to %d, %v", weighted, err)
	}
	if _, err := extension(maxCents, 1_000_001); err == nil {
		t.Fatal("overflow accepted")
	}

	lines := []pricedLine{{list: 5, billed: 4}, {list: 4, billed: 4}, {list: 2, billed: 2}}
	// These synthetic tax and fee cents exercise additive reconciliation only.
	out, err := priceBasket(lines, 3, 4, 2, 1)
	if err != nil || out != (totals{subtotal: 11, itemDiscount: 1, discount: 8, taxable: 3, tax: 2, charges: 1, total: 6}) {
		t.Fatalf("pricing components: %+v, %v", out, err)
	}
	if got := []int64{lines[0].invoiceDiscount, lines[1].invoiceDiscount, lines[2].invoiceDiscount}; !slices.Equal(got, []int64{1, 1, 1}) {
		t.Fatalf("allocated invoice discount: %v", got)
	}
	if got := []int64{lines[0].loyaltyDiscount, lines[1].loyaltyDiscount, lines[2].loyaltyDiscount}; !slices.Equal(got, []int64{2, 2, 0}) {
		t.Fatalf("allocated loyalty discount: %v", got)
	}
	if _, err := priceBasket(lines, 8, 3, 0, 0); err == nil {
		t.Fatal("discount exceeds remainder")
	}
	if _, err := priceBasket(lines, 10, 0, 1, 0); err == nil {
		t.Fatal("tax requires a positive taxable amount")
	}
	if got := distribute(1, []int64{250_000, 250_000, 250_000}, 750_000); !slices.Equal(got, []int64{1, 0, 0}) {
		t.Fatalf("stable tie: %v", got)
	}
}
