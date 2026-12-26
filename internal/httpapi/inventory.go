package httpapi

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"herathsuperpos/backend/internal/inventory"
)

type inventoryRoutes struct{ inventory.Service }

func registerInventory(mux *http.ServeMux, db *sql.DB, auth identityRoutes) {
	api := inventoryRoutes{inventory.New(db)}
	handle := func(pattern string, handler adminHandler) {
		mux.HandleFunc(pattern, auth.protected(handler))
	}
	handle("GET /api/v1/stock-locations", api.listLocations)
	handle("POST /api/v1/stock-locations", api.saveLocation)
	handle("PATCH /api/v1/stock-locations/{id}", api.saveLocation)
	handle("GET /api/v1/stock-receipts", api.listReceipts)
	handle("POST /api/v1/stock-receipts", api.postReceipt)
	handle("GET /api/v1/stock-receipts/{id}", api.getReceipt)
	handle("GET /api/v1/inventory", api.overview)
	handle("GET /api/v1/inventory/{id}", api.overview)
	handle("GET /api/v1/stock-movements", api.movements)
	handle("POST /api/v1/stock-adjustments/preview", api.adjustment)
	handle("POST /api/v1/stock-adjustments", api.adjustment)
}

func (api inventoryRoutes) listLocations(w http.ResponseWriter, r *http.Request, _, _ string) error {
	q, limit, err := inventoryListQuery(r.URL.RawQuery, true)
	if err != nil {
		return err
	}
	result, err := api.Locations(r.Context(), q.Get("q"), q.Get("cursor"), q.Get("active") == "true", limit)
	if err == nil {
		writeJSON(w, http.StatusOK, result)
	}
	return err
}

func (api inventoryRoutes) listReceipts(w http.ResponseWriter, r *http.Request, _, _ string) error {
	q, limit, err := inventoryListQuery(r.URL.RawQuery, false)
	if err != nil {
		return err
	}
	result, err := api.Receipts(r.Context(), q.Get("q"), q.Get("cursor"), limit)
	if err == nil {
		writeJSON(w, http.StatusOK, result)
	}
	return err
}

func inventoryListQuery(raw string, allowActive bool) (url.Values, int, error) {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return nil, 0, errRequest
	}
	limit := 30
	for key, values := range q {
		if len(values) != 1 {
			return nil, 0, errRequest
		}
		value := values[0]
		switch key {
		case "q":
			if !utf8.ValidString(value) || utf8.RuneCountInString(value) > 120 || strings.ContainsFunc(value, unicode.IsControl) {
				return nil, 0, errRequest
			}
		case "active":
			if !allowActive || (value != "true" && value != "false") {
				return nil, 0, errRequest
			}
		case "cursor":
			if !idPattern.MatchString(value) {
				return nil, 0, errRequest
			}
		case "limit":
			limit, err = strconv.Atoi(value)
			if err != nil || limit < 1 || limit > 100 {
				return nil, 0, errRequest
			}
		default:
			return nil, 0, errRequest
		}
	}
	return q, limit, nil
}

func (api inventoryRoutes) saveLocation(w http.ResponseWriter, r *http.Request, actor, requestID string) error {
	changes, revision, status, err := catalogueChanges(w, r, 8192, "storage_location_name", "location_status",
		"storage_location_name_english", "storage_location_name_sinhala", "storage_location_name_tamil")
	if err != nil {
		return err
	}
	change := inventory.LocationChange{}
	if name, ok := changes["storage_location_name_english"]; ok {
		change.English = &name
	}
	if name, ok := changes["storage_location_name"]; ok {
		if change.English != nil {
			return errRequest
		}
		change.English = &name
	}
	if name, ok := changes["storage_location_name_sinhala"]; ok {
		change.Sinhala = &name
	}
	if name, ok := changes["storage_location_name_tamil"]; ok {
		change.Tamil = &name
	}
	if state, ok := changes["location_status"]; ok {
		change.Status = &state
	}
	out, err := api.SaveLocation(r.Context(), actor, requestID, r.PathValue("id"), revision, change)
	if err == nil {
		writeJSON(w, status, out)
	}
	return err
}

func (api inventoryRoutes) getReceipt(w http.ResponseWriter, r *http.Request, _, _ string) error {
	id := r.PathValue("id")
	if !idPattern.MatchString(id) {
		return errRequest
	}
	out, err := api.Receipt(r.Context(), id)
	if err == nil {
		writeJSON(w, http.StatusOK, out)
	}
	return err
}

func (api inventoryRoutes) postReceipt(w http.ResponseWriter, r *http.Request, actor, trace string) error {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !idPattern.MatchString(keys[0]) {
		return errRequest
	}
	data, err := readJSON(w, r, 96*1024, "kind", "supplier_id", "supplier_invoice_number",
		"supplier_billing_date", "received_at", "verification_reference", "rows")
	var input inventory.ReceiptInput
	var rows []json.RawMessage
	if err != nil || !required(data, "kind", &input.Kind) || !required(data, "rows", &rows) {
		return errRequest
	}
	if !readReceiptStrings(data, map[string]*string{
		"supplier_id": &input.SupplierID, "supplier_invoice_number": &input.Invoice,
		"supplier_billing_date": &input.BillingDate, "received_at": &input.Arrival, "verification_reference": &input.Verification,
	}) {
		return errRequest
	}
	for _, raw := range rows {
		row, err := parseObject(bytes.NewReader(raw), "product_id", "batch_number", "expiry_date",
			"received_quantity", "unit_purchase_cost", "storage_location_id", "stock_condition")
		var item inventory.ReceiptRowInput
		if err != nil || !required(row, "product_id", &item.ProductID) ||
			!required(row, "received_quantity", &item.Quantity) || !required(row, "unit_purchase_cost", &item.Cost) ||
			!readReceiptStrings(row, map[string]*string{"batch_number": &item.Number, "expiry_date": &item.Expiry,
				"storage_location_id": &item.LocationID, "stock_condition": &item.Condition}) {
			return errRequest
		}
		input.Rows = append(input.Rows, item)
	}
	out, replay, err := api.PostReceipt(r.Context(), actor, trace, strings.ToLower(keys[0]), input)
	if err != nil {
		return err
	}
	status := http.StatusCreated
	if replay {
		status = http.StatusOK
	}
	w.Header().Set("Location", "/api/v1/stock-receipts/"+out.ID)
	writeJSON(w, status, out)
	return nil
}

func readReceiptStrings(data map[string]json.RawMessage, fields map[string]*string) bool {
	for key, output := range fields {
		if data[key] != nil && !required(data, key, output) {
			return false
		}
	}
	return true
}
