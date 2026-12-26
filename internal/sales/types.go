package sales

import (
	"database/sql"
	"errors"
	"regexp"
	"time"

	"herathsuperpos/backend/internal/inventory"
)

const MaxItems = 500
const MaxPayments = 32

var (
	ErrPriceChanged = errors.New("sale quote changed")
	ErrBalance      = errors.New("payment exceeds the outstanding balance")
	ErrReference    = errors.New("payment reference conflicts")
	ErrSaleState    = errors.New("sale is not posted")
	ErrInactive     = errors.New("product is not active")
	ErrLegacyID     = errors.New("unmapped legacy product ID")
)

var UUID = regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$`)
var money = regexp.MustCompile(`^(0|[1-9][0-9]{0,15})\.[0-9]{2}$`)
var reference = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}:[A-Za-z0-9][A-Za-z0-9._-]*$`)

type Item struct {
	ProductID     string
	Quantity      string
	ExpectedPrice string
	LegacyID      int64
}

type Payment struct {
	Method, Amount, Reference, Status string
}

type Input struct {
	Customer, ExpectedTotal, InvoiceDiscount, LoyaltyDiscount string
	PointsEarned, PointsRedeemed                              int32
	Items                                                     []Item
	Payments                                                  []Payment
	LegacyMethod, LegacyReference                             string
}

type Receipt struct {
	ID        string    `json:"transaction_id"`
	Invoice   string    `json:"invoice_number"`
	Time      time.Time `json:"transaction_date_and_time"`
	Currency  string    `json:"currency"`
	Subtotal  string    `json:"subtotal"`
	Discount  string    `json:"total_discount"`
	Tax       string    `json:"tax_amount"`
	Charges   string    `json:"additional_charges"`
	Total     string    `json:"grand_total"`
	Confirmed string    `json:"confirmed_total"`
	Due       string    `json:"outstanding_balance"`
	Status    string    `json:"payment_status"`
}

type PaymentReceipt struct {
	ID        string `json:"payment_id"`
	SaleID    string `json:"transaction_id"`
	Amount    string `json:"payment_amount"`
	Due       string `json:"outstanding_balance"`
	Status    string `json:"payment_status"`
	LegStatus string `json:"payment_leg_status"`
}

type Service struct {
	db        *sql.DB
	inventory inventory.Service
	legacy    map[int64]string
	now       func() time.Time
}

func New(db *sql.DB, legacy map[int64]string) Service {
	return Service{db: db, inventory: inventory.New(db), legacy: legacy, now: time.Now}
}
