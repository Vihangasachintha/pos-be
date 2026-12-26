package sales

import (
	"slices"
	"strings"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/database"
)

func normalizePayment(p Payment, collection bool) (Payment, error) {
	if !money.MatchString(p.Amount) || p.Amount == "0.00" {
		return p, database.InvalidField("payment_amount")
	}
	if p.Status == "" {
		p.Status = "confirmed"
	}
	if p.Status != "confirmed" && p.Status != "pending" && !(collection && p.Status == "failed") {
		return p, database.InvalidField("payment_leg_status")
	}
	switch p.Method {
	case "cash":
		if p.Reference != "" || p.Status != "confirmed" {
			return p, database.InvalidField("payment_method")
		}
	case "card", "qr", "bank_transfer":
		if len(p.Reference) > 120 || !reference.MatchString(p.Reference) {
			return p, database.InvalidField("payment_reference")
		}
	default:
		return p, database.InvalidField("payment_method")
	}
	return p, nil
}

func normalizeInput(in Input) (Input, error) {
	legacy := in.LegacyMethod != ""
	if len(in.Items) == 0 || len(in.Items) > MaxItems {
		return in, database.InvalidField("items")
	}
	if len(in.Payments) > MaxPayments {
		return in, database.InvalidField("payments")
	}
	if in.Customer != "" && !UUID.MatchString(in.Customer) {
		return in, database.InvalidField("customer_id")
	}
	in.Customer = strings.ToLower(in.Customer)
	if !legacy && !money.MatchString(in.ExpectedTotal) {
		return in, database.InvalidField("expected_grand_total")
	}
	if in.InvoiceDiscount == "" {
		in.InvoiceDiscount = "0.00"
	}
	if in.LoyaltyDiscount == "" {
		in.LoyaltyDiscount = "0.00"
	}
	if !money.MatchString(in.InvoiceDiscount) {
		return in, database.InvalidField("invoice_discount")
	}
	if !money.MatchString(in.LoyaltyDiscount) || in.Customer == "" && in.LoyaltyDiscount != "0.00" {
		return in, database.InvalidField("loyalty_discount")
	}
	if in.PointsEarned < 0 || in.Customer == "" && in.PointsEarned != 0 {
		return in, database.InvalidField("loyalty_points_earned")
	}
	if in.PointsRedeemed < 0 || in.Customer == "" && in.PointsRedeemed != 0 {
		return in, database.InvalidField("loyalty_points_redeemed")
	}
	in.Items = slices.Clone(in.Items)
	for i := range in.Items {
		item := &in.Items[i]
		if !legacy && (!UUID.MatchString(item.ProductID) || !money.MatchString(item.ExpectedPrice)) {
			return in, database.InvalidField("items")
		}
		if err := catalogue.ValidateQuantity("kg", item.Quantity, "quantity", false); err != nil {
			return in, err
		}
		item.ProductID = strings.ToLower(item.ProductID)
		if strings.Contains(item.Quantity, ".") {
			item.Quantity = strings.TrimSuffix(strings.TrimRight(item.Quantity, "0"), ".")
		}
	}
	in.Payments = append([]Payment{}, in.Payments...)
	for i, payment := range in.Payments {
		var err error
		in.Payments[i], err = normalizePayment(payment, false)
		if err != nil {
			return in, err
		}
	}
	if legacy {
		if _, err := normalizePayment(Payment{Method: in.LegacyMethod, Reference: in.LegacyReference, Amount: "0.01"}, false); err != nil {
			return in, err
		}
	}
	return in, nil
}
