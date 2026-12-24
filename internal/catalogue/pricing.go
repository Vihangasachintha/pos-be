package catalogue

import (
	"math/big"
	"regexp"
	"strings"

	"herathsuperpos/backend/internal/database"
)

var decimalInput = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+)?$`)

func validDecimal(value string, whole, scale int) bool {
	integer, fraction, _ := strings.Cut(value, ".")
	return len(integer) <= whole && len(fraction) <= scale && decimalInput.MatchString(value)
}

func scaled(value string, scale int) *big.Int {
	integer, fraction, _ := strings.Cut(value, ".")
	result, _ := new(big.Int).SetString(integer+fraction+strings.Repeat("0", scale-len(fraction)), 10)
	return result
}

// BillingPrice is the shared catalogue quote in LKR. Calculate with exact
// minor units and round a positive half cent up once, after applying the offer.
func BillingPrice(list, offer string) (string, error) {
	if !validDecimal(list, 16, 2) {
		return "", database.InvalidField("unit_selling_price")
	}
	if !validDecimal(offer, 3, 4) || scaled(offer, 4).Cmp(big.NewInt(1_000_000)) > 0 {
		return "", database.InvalidField("offer_rate")
	}
	rate := new(big.Int).Sub(big.NewInt(1_000_000), scaled(offer, 4))
	cents := scaled(list, 2)
	cents.Mul(cents, rate)
	cents.Add(cents, big.NewInt(500_000))
	cents.Quo(cents, big.NewInt(1_000_000))
	digits := cents.String()
	if len(digits) < 3 {
		digits = strings.Repeat("0", 3-len(digits)) + digits
	}
	return digits[:len(digits)-2] + "." + digits[len(digits)-2:], nil
}

// ValidateQuantity checks the catalogue unit and supported decimal precision.
// Minimum stock permits zero; a future posting caller can require a positive quantity.
func ValidateQuantity(unit, value, field string, allowZero bool) error {
	if unit != "piece" && unit != "kg" && unit != "litre" {
		return database.InvalidField("unit_of_measure")
	}
	if !validDecimal(value, 12, 6) {
		return database.InvalidField(field)
	}
	_, fraction, _ := strings.Cut(value, ".")
	if (unit == "piece" && strings.Trim(fraction, "0") != "") ||
		(!allowZero && scaled(value, 6).Sign() == 0) {
		return database.InvalidField(field)
	}
	return nil
}
