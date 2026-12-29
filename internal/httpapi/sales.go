package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/identity"
	"herathsuperpos/backend/internal/inventory"
	"herathsuperpos/backend/internal/sales"
)

type saleRoutes struct {
	sales.Service
	readOnly bool
}

func registerSales(mux *http.ServeMux, db *sql.DB, auth identityRoutes, legacy map[int64]string) {
	api := saleRoutes{Service: sales.New(db, legacy)}
	handle := func(pattern string, next adminHandler, legacyReply bool) {
		mux.HandleFunc(pattern, auth.salesRoute(next, legacyReply))
	}
	handle("POST /api/v1/sales", api.postSale, false)
	handle("POST /api/v1/sales/{id}/payments", api.collect, false)
	handle("POST /api/v1/sales/{id}/refund-preview", api.previewRefund, false)
	handle("POST /api/v1/sales/{id}/refunds", api.reserveRefund, false)
	handle("POST /api/v1/sales/{id}/refunds/{leg}/settlement", api.resolveRefund, false)
	if len(legacy) > 0 {
		handle("POST /api/sales", api.legacySale, true)
	}
}

func (auth identityRoutes) salesRoute(next adminHandler, legacyReply bool) http.HandlerFunc {
	return auth.routeWithErrors(func(w http.ResponseWriter, r *http.Request, trace string) error {
		profile, err := auth.service.Profile(r.Context(), auth.token(r), trace)
		if err != nil {
			return err
		}
		return next(w, r, profile.AdminID, trace)
	}, func(w http.ResponseWriter, trace string, err error) {
		writeSaleError(w, trace, err, legacyReply)
	})
}

func saleKey(r *http.Request) (string, error) {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !idPattern.MatchString(keys[0]) {
		return "", errRequest
	}
	return strings.ToLower(keys[0]), nil
}

func optional[T any](data map[string]json.RawMessage, key string, value *T) bool {
	return data[key] == nil || required(data, key, value)
}

func (api saleRoutes) postSale(w http.ResponseWriter, r *http.Request, actor, trace string) error {
	key, err := saleKey(r)
	if err != nil {
		return err
	}
	data, err := readJSON(w, r, 128*1024, "customer_id", "expected_grand_total", "items", "payments", "invoice_discount",
		"loyalty_discount", "loyalty_points_earned", "loyalty_points_redeemed")
	var in sales.Input
	var items, payments []json.RawMessage
	if err != nil || !required(data, "expected_grand_total", &in.ExpectedTotal) || !required(data, "items", &items) ||
		!required(data, "payments", &payments) || !optional(data, "invoice_discount", &in.InvoiceDiscount) ||
		!optional(data, "loyalty_discount", &in.LoyaltyDiscount) || !optional(data, "loyalty_points_earned", &in.PointsEarned) ||
		!optional(data, "loyalty_points_redeemed", &in.PointsRedeemed) {
		return errRequest
	}
	if customer := data["customer_id"]; customer != nil && !bytes.Equal(customer, []byte("null")) {
		if !required(data, "customer_id", &in.Customer) || !idPattern.MatchString(in.Customer) {
			return errRequest
		}
	}
	if len(items) == 0 || len(items) > sales.MaxItems {
		return database.InvalidField("items")
	}
	if len(payments) > sales.MaxPayments {
		return database.InvalidField("payments")
	}
	seen := make(map[string]bool, len(items))
	for _, row := range items {
		fields, err := parseObject(bytes.NewReader(row), "product_id", "quantity", "expected_unit_billing_price")
		var item sales.Item
		if err != nil || !required(fields, "product_id", &item.ProductID) || !required(fields, "quantity", &item.Quantity) ||
			!required(fields, "expected_unit_billing_price", &item.ExpectedPrice) {
			return errRequest
		}
		id := strings.ToLower(item.ProductID)
		if seen[id] {
			return database.InvalidField("items")
		}
		seen[id] = true
		in.Items = append(in.Items, item)
	}
	for _, row := range payments {
		fields, err := parseObject(bytes.NewReader(row), "payment_method", "payment_amount", "payment_reference", "payment_leg_status")
		payment, valid := parsePayment(fields)
		if err != nil || !valid {
			return errRequest
		}
		in.Payments = append(in.Payments, payment)
	}
	out, replay, err := api.Post(r.Context(), actor, trace, key, in)
	if err == nil {
		writeSaleResult(w, replay, out.Receipt)
	}
	return err
}

func (api saleRoutes) collect(w http.ResponseWriter, r *http.Request, actor, trace string) error {
	key, err := saleKey(r)
	id := r.PathValue("id")
	if err != nil || !idPattern.MatchString(id) {
		return errRequest
	}
	fields, err := readJSON(w, r, 4096, "payment_method", "payment_amount", "payment_reference", "payment_leg_status")
	payment, valid := parsePayment(fields)
	if err != nil || !valid {
		return errRequest
	}
	out, replay, err := api.Collect(r.Context(), actor, trace, key, id, payment)
	if err == nil {
		writeSaleResult(w, replay, out)
	}
	return err
}

func parsePayment(fields map[string]json.RawMessage) (sales.Payment, bool) {
	var payment sales.Payment
	valid := required(fields, "payment_method", &payment.Method) && required(fields, "payment_amount", &payment.Amount) &&
		optional(fields, "payment_reference", &payment.Reference) && optional(fields, "payment_leg_status", &payment.Status)
	return payment, valid
}

func (api saleRoutes) legacySale(w http.ResponseWriter, r *http.Request, actor, trace string) error {
	key, err := saleKey(r)
	if err != nil {
		return err
	}
	fields, err := readJSON(w, r, 64*1024, "payment_method", "discount_amount", "items", "payment_reference")
	var in sales.Input
	var rows []json.RawMessage
	if err != nil || !required(fields, "payment_method", &in.LegacyMethod) ||
		!slices.Contains([]string{"cash", "card", "bank_transfer"}, in.LegacyMethod) || !required(fields, "items", &rows) ||
		!optional(fields, "discount_amount", &in.InvoiceDiscount) || !optional(fields, "payment_reference", &in.LegacyReference) {
		return errRequest
	}
	if len(rows) == 0 || len(rows) > sales.MaxItems {
		return database.InvalidField("items")
	}
	if fields["discount_amount"] != nil {
		whole, fraction, _ := strings.Cut(in.InvoiceDiscount, ".")
		if len(whole) == 0 || len(whole) > 8 || len(fraction) > 2 || strings.Trim(whole+fraction, "0123456789") != "" ||
			(len(fraction) == 0 && strings.Contains(in.InvoiceDiscount, ".")) {
			return database.InvalidField("discount_amount")
		}
		in.InvoiceDiscount = strings.TrimLeft(whole, "0")
		if in.InvoiceDiscount == "" {
			in.InvoiceDiscount = "0"
		}
		in.InvoiceDiscount += "." + fraction + strings.Repeat("0", 2-len(fraction))
	}
	quantities := make(map[int64]int64)
	for _, row := range rows {
		item, err := parseObject(bytes.NewReader(row), "product_id", "quantity")
		var id, quantity int64
		if err != nil || !required(item, "product_id", &id) || !required(item, "quantity", &quantity) ||
			id <= 0 || id > 9_007_199_254_740_991 || quantity <= 0 || quantity > 999_999_999_999-quantities[id] {
			return database.InvalidField("items")
		}
		quantities[id] += quantity
	}
	ids := make([]int64, 0, len(quantities))
	for id := range quantities {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		in.Items = append(in.Items, sales.Item{LegacyID: id, Quantity: strconv.FormatInt(quantities[id], 10)})
	}
	out, replay, err := api.Post(r.Context(), actor, trace, key, in)
	if err == nil {
		writeSaleResult(w, replay, out.Legacy)
	}
	return err
}

func writeSaleResult(w http.ResponseWriter, replay bool, body any) {
	status := http.StatusCreated
	if replay {
		status = http.StatusOK
	}
	writeJSON(w, status, body)
}

func writeSaleError(w http.ResponseWriter, trace string, err error, legacy bool) {
	status := http.StatusServiceUnavailable
	body := errorBody{RequestID: trace, Code: "TEMPORARILY_UNAVAILABLE"}
	var invalid database.InvalidField
	switch {
	case errors.Is(err, errRequest):
		status, body.Code = http.StatusBadRequest, "INVALID_REQUEST"
	case errors.Is(err, identity.ErrSession):
		status, body.Code = http.StatusUnauthorized, "AUTHENTICATION_REQUIRED"
	case errors.Is(err, errOrigin):
		status, body.Code = http.StatusForbidden, "FORBIDDEN"
	case errors.Is(err, database.ErrNotFound):
		status, body.Code = http.StatusNotFound, "RECORD_NOT_FOUND"
	case errors.Is(err, database.ErrCommandKey):
		status, body.Code = http.StatusConflict, "IDEMPOTENCY_CONFLICT"
	case errors.Is(err, inventory.ErrInsufficientStock):
		status, body.Code = http.StatusConflict, "INSUFFICIENT_STOCK"
	case errors.Is(err, sales.ErrPriceChanged):
		status, body.Code = http.StatusConflict, "PRICE_CHANGED"
	case errors.Is(err, sales.ErrBalance):
		status, body.Code = http.StatusConflict, "BALANCE_CHANGED"
	case errors.Is(err, sales.ErrReference):
		status, body.Code = http.StatusConflict, "PAYMENT_REFERENCE_CONFLICT"
	case errors.Is(err, sales.ErrSaleState):
		status, body.Code = http.StatusConflict, "SALE_STATE_CONFLICT"
	case errors.Is(err, sales.ErrRefundLimit), errors.Is(err, inventory.ErrLedgerConflict):
		status, body.Code = http.StatusConflict, "REFUND_LIMIT_CHANGED"
	case errors.Is(err, sales.ErrRefundState):
		status, body.Code = http.StatusConflict, "REFUND_STATE_CONFLICT"
	case errors.Is(err, sales.ErrRefundReference):
		status, body.Code = http.StatusConflict, "REFUND_REFERENCE_CONFLICT"
	case errors.Is(err, sales.ErrInactive), errors.Is(err, sales.ErrLegacyID):
		status, body.Code, body.Field = http.StatusUnprocessableEntity, "VALIDATION_FAILED", "items"
	case errors.As(err, &invalid):
		status, body.Code, body.Field = http.StatusUnprocessableEntity, "VALIDATION_FAILED", string(invalid)
	default:
		if !errors.Is(err, context.Canceled) {
			slog.Warn("Sales operation unavailable", "request_id", trace)
		}
	}
	if legacy {
		message := http.StatusText(status)
		if status == http.StatusUnprocessableEntity {
			message = "Validation failed."
		}
		writeJSON(w, status, struct {
			errorBody
			Success bool   `json:"success"`
			Message string `json:"message"`
		}{errorBody: body, Message: message})
		return
	}
	writeJSON(w, status, body)
}
