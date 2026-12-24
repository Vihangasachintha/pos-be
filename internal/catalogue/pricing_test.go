package catalogue

import "testing"

func TestBillingPrice(t *testing.T) {
	for _, tt := range []struct{ list, offer, want string }{
		{"350.00", "10", "315.00"},
		{"0.01", "50", "0.01"},
		{"0.01", "50.0001", "0.00"},
		{"9999999999999999.99", "0", "9999999999999999.99"},
		{"350", "100.0000", "0.00"},
		{"0.00", "7.1250", "0.00"},
		{"1.001", "0", ""},
		{"1", "100.0001", ""},
		{"1", "1.00001", ""},
		{"-1", "0", ""},
		{"", "0", ""},
		{"1e3", "0", ""},
	} {
		actual, err := BillingPrice(tt.list, tt.offer)
		if (err == nil) != (tt.want != "") || actual != tt.want {
			t.Errorf("BillingPrice(%q, %q) = %q, %v; want %q", tt.list, tt.offer, actual, err, tt.want)
		}
	}
}

func TestQuantityPrecision(t *testing.T) {
	for _, tt := range []struct {
		unit, quantity   string
		allowZero, valid bool
	}{
		{"piece", "1.000000", true, true},
		{"piece", "1.000001", true, false},
		{"kg", "0.750001", true, true},
		{"kg", "0.7500001", true, false},
		{"litre", "0.000000", true, true},
		{"litre", "0.000000", false, false},
		{"kg", "-1", true, false},
		{"piece", "", true, false},
		{"box", "1", true, false},
	} {
		if err := ValidateQuantity(tt.unit, tt.quantity, "quantity", tt.allowZero); (err == nil) != tt.valid {
			t.Errorf("ValidateQuantity(%q, %q, allowZero=%t) = %v", tt.unit, tt.quantity, tt.allowZero, err)
		}
	}
}
