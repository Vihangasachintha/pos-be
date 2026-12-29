package httpapi

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"

	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/sales"
)

func registerSalesReporting(mux *http.ServeMux, db *sql.DB, auth identityRoutes, readOnly bool) {
	api := saleRoutes{Service: sales.New(db, nil), readOnly: readOnly}
	mux.HandleFunc("GET /api/v1/sales", auth.salesRoute(api.history, false))
	mux.HandleFunc("GET /api/v1/sales/{id}", auth.salesRoute(api.detail, false))
}

var historyMoney = regexp.MustCompile(`^(0|[1-9][0-9]{0,15})\.[0-9]{2}$`)

func (api saleRoutes) history(w http.ResponseWriter, r *http.Request, _, _ string) error {
	q, limit, err := stockQuery(r.URL.RawQuery, nil, []string{"date_from", "date_to"}, map[string][]string{
		"payment_method": {"cash", "card", "qr", "bank_transfer"}, "payment_status": {"unpaid", "partial", "paid"},
		"discount_applied": {"yes", "no"}, "sale_status": {"posted"},
	}, "q", "time_from", "time_to", "total_min", "total_max")
	if err != nil || !dateRange(q, "date_from", "date_to") {
		return errRequest
	}
	from, to := q.Get("time_from"), q.Get("time_to")
	for _, value := range []string{from, to} {
		if value == "" || value == "24:00" && value == to {
			continue
		}
		if _, err := time.Parse("15:04", value); err != nil || len(value) != 5 {
			return errRequest
		}
	}
	if from == "24:00" || from != "" && to != "" && from >= to {
		return errRequest
	}
	min, max := q.Get("total_min"), q.Get("total_max")
	if min != "" && !historyMoney.MatchString(min) || max != "" && !historyMoney.MatchString(max) ||
		min != "" && max != "" && (len(min) > len(max) || len(min) == len(max) && min > max) {
		return errRequest
	}
	out, err := api.History(r.Context(), sales.HistoryQuery{Search: q.Get("q"), From: q.Get("date_from"), To: q.Get("date_to"),
		TimeFrom: from, TimeTo: to, Method: q.Get("payment_method"), Status: q.Get("payment_status"), Discount: q.Get("discount_applied"),
		Min: min, Max: max, PostedOnly: q.Get("sale_status") == "posted", Cursor: q.Get("cursor"), Limit: limit})
	if err == nil {
		writeJSON(w, http.StatusOK, out)
	}
	return err
}

func (api saleRoutes) detail(w http.ResponseWriter, r *http.Request, _, _ string) error {
	id := r.PathValue("id")
	if !idPattern.MatchString(id) {
		return errRequest
	}
	out, err := api.Detail(r.Context(), strings.ToLower(id))
	if err == nil {
		out.ReadOnly = api.readOnly
		writeJSON(w, http.StatusOK, out)
	}
	return err
}

func parseReturnLines(fields map[string]json.RawMessage) ([]sales.ReturnLine, error) {
	var rows []json.RawMessage
	if !required(fields, "lines", &rows) {
		return nil, errRequest
	}
	if len(rows) == 0 || len(rows) > sales.MaxItems {
		return nil, database.InvalidField("lines")
	}
	lines := make([]sales.ReturnLine, 0, len(rows))
	for _, row := range rows {
		f, err := parseObject(bytes.NewReader(row), "sale_item_id", "returned_quantity", "restocked_quantity", "disposition")
		var line sales.ReturnLine
		if err != nil || !required(f, "sale_item_id", &line.ID) || !required(f, "returned_quantity", &line.Quantity) ||
			!required(f, "restocked_quantity", &line.Restock) || !required(f, "disposition", &line.Disposition) {
			return nil, errRequest
		}
		lines = append(lines, line)
	}
	return lines, nil
}

func (api saleRoutes) previewRefund(w http.ResponseWriter, r *http.Request, _, _ string) error {
	id := r.PathValue("id")
	if !idPattern.MatchString(id) {
		return errRequest
	}
	fields, err := readJSON(w, r, 128*1024, "lines")
	if err != nil {
		return err
	}
	lines, err := parseReturnLines(fields)
	if err != nil {
		return err
	}
	out, err := api.PreviewRefund(r.Context(), strings.ToLower(id), lines)
	if err == nil {
		writeJSON(w, http.StatusOK, out)
	}
	return err
}

func (api saleRoutes) reserveRefund(w http.ResponseWriter, r *http.Request, actor, trace string) error {
	id := r.PathValue("id")
	key, err := saleKey(r)
	if err != nil || !idPattern.MatchString(id) {
		return errRequest
	}
	fields, err := readJSON(w, r, 128*1024, "lines", "legs", "reason")
	if err != nil {
		return err
	}
	lines, err := parseReturnLines(fields)
	if err != nil {
		return err
	}
	var reason string
	var rows []json.RawMessage
	if !required(fields, "reason", &reason) || !required(fields, "legs", &rows) {
		return errRequest
	}
	if len(rows) == 0 || len(rows) > sales.MaxPayments {
		return database.InvalidField("legs")
	}
	in := sales.RefundInput{Lines: lines, Reason: reason}
	for _, row := range rows {
		f, err := parseObject(bytes.NewReader(row), "payment_id", "refund_amount", "refund_reference", "refund_status")
		var leg sales.RefundTender
		if err != nil || !required(f, "payment_id", &leg.Payment) || !required(f, "refund_amount", &leg.Amount) ||
			!required(f, "refund_status", &leg.Status) || !optional(f, "refund_reference", &leg.Reference) {
			return errRequest
		}
		in.Legs = append(in.Legs, leg)
	}
	out, replay, err := api.ReserveRefund(r.Context(), actor, trace, key, strings.ToLower(id), in)
	if err == nil {
		writeSaleResult(w, replay, out)
	}
	return err
}

func (api saleRoutes) resolveRefund(w http.ResponseWriter, r *http.Request, actor, trace string) error {
	id, leg := r.PathValue("id"), r.PathValue("leg")
	key, err := saleKey(r)
	if err != nil || !idPattern.MatchString(id) || !idPattern.MatchString(leg) {
		return errRequest
	}
	fields, err := readJSON(w, r, 4096, "refund_status", "refund_reference")
	var change sales.Settlement
	if err != nil || !required(fields, "refund_status", &change.Status) || !optional(fields, "refund_reference", &change.Reference) {
		return errRequest
	}
	out, replay, err := api.ResolveRefund(r.Context(), actor, trace, key, strings.ToLower(id), strings.ToLower(leg), change)
	if err == nil {
		writeSaleResult(w, replay, out)
	}
	return err
}
