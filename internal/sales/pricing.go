package sales

import (
	"math/big"
	"slices"
	"strconv"
	"strings"

	"herathsuperpos/backend/internal/database"
)

const maxCents int64 = 999_999_999_999_999_999
const quantityScale int64 = 1_000_000

func scaled(value string, scale int) int64 {
	whole, fraction, _ := strings.Cut(value, ".")
	result, err := strconv.ParseInt(whole+fraction+strings.Repeat("0", scale-len(fraction)), 10, 64)
	if err != nil {
		panic("invalid validated sale decimal")
	}
	return result
}

func amount(cents int64) string {
	digits := strconv.FormatInt(cents, 10)
	if len(digits) < 3 {
		digits = strings.Repeat("0", 3-len(digits)) + digits
	}
	return digits[:len(digits)-2] + "." + digits[len(digits)-2:]
}

func extension(price, quantity int64) (int64, error) {
	result := new(big.Int).Mul(big.NewInt(price), big.NewInt(quantity))
	result.Add(result, big.NewInt(quantityScale/2))
	result.Quo(result, big.NewInt(quantityScale))
	if !result.IsInt64() || result.Int64() > maxCents {
		return 0, database.InvalidField("grand_total")
	}
	return result.Int64(), nil
}

// distribute assigns exact minor units in stable input order when remainders tie.
// Weights can be remaining cents or the millionths in physical batch allocations.
func distribute(total int64, weights []int64, sum int64) []int64 {
	out := make([]int64, len(weights))
	if total == 0 {
		return out
	}
	type remainder struct {
		index int
		value int64
	}
	ranks := make([]remainder, len(weights))
	var product, quotient, rest big.Int
	denominator := big.NewInt(sum)
	remaining := total
	for i, weight := range weights {
		product.Mul(big.NewInt(weight), big.NewInt(total))
		quotient.QuoRem(&product, denominator, &rest)
		out[i] = quotient.Int64()
		remaining -= out[i]
		ranks[i] = remainder{i, rest.Int64()}
	}
	slices.SortStableFunc(ranks, func(a, b remainder) int {
		if a.value == b.value {
			return 0
		}
		if a.value > b.value {
			return -1
		}
		return 1
	})
	for _, rank := range ranks[:remaining] {
		out[rank.index]++
	}
	return out
}

type pricedLine struct {
	product
	quantity, list, billed, invoiceDiscount, loyaltyDiscount int64
}

type totals struct {
	subtotal, itemDiscount, discount, taxable, tax, charges, total int64
}

// priceBasket calculates line extensions before offers and after offers separately.
// Development supplies no tax or fees. Explicit configured amounts are passed by
// policy, never inferred from a submitted total.
func priceBasket(lines []pricedLine, invoiceDiscount, loyaltyDiscount, tax, charges int64) (totals, error) {
	var out totals
	weights := make([]int64, len(lines))
	for i, line := range lines {
		if line.list > maxCents-out.subtotal {
			return out, database.InvalidField("grand_total")
		}
		out.subtotal += line.list
		out.itemDiscount += line.list - line.billed
		weights[i] = line.billed
	}
	remainder := out.subtotal - out.itemDiscount
	if invoiceDiscount > remainder {
		return out, database.InvalidField("invoice_discount")
	}
	invoice := distribute(invoiceDiscount, weights, remainder)
	remainder -= invoiceDiscount
	if loyaltyDiscount > remainder {
		return out, database.InvalidField("loyalty_discount")
	}
	for i := range lines {
		lines[i].invoiceDiscount = invoice[i]
		weights[i] -= invoice[i]
	}
	loyalty := distribute(loyaltyDiscount, weights, remainder)
	for i := range lines {
		lines[i].loyaltyDiscount = loyalty[i]
	}
	out.discount = out.itemDiscount + invoiceDiscount + loyaltyDiscount
	out.tax, out.charges = tax, charges
	merchandise := out.subtotal - out.discount
	if tax < 0 || tax > 0 && merchandise == 0 {
		return out, database.InvalidField("tax_amount")
	}
	if charges < 0 {
		return out, database.InvalidField("additional_charges")
	}
	if tax > maxCents-merchandise || charges > maxCents-merchandise-tax {
		return out, database.InvalidField("grand_total")
	}
	if tax > 0 {
		out.taxable = merchandise
	}
	out.total = merchandise + tax + charges
	return out, nil
}
