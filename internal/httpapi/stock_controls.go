package httpapi

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"herathsuperpos/backend/internal/inventory"
)

func stockQuery(raw string, ids, dates []string, enums map[string][]string, search ...string) (url.Values, int, error) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return nil, 0, errRequest
	}
	limit := 30
	for key, list := range values {
		if len(list) != 1 {
			return nil, 0, errRequest
		}
		value := list[0]
		switch {
		case key == "limit":
			limit, err = strconv.Atoi(value)
			if err != nil || limit < 1 || limit > 100 {
				return nil, 0, errRequest
			}
		case key == "cursor" || slices.Contains(ids, key):
			if !idPattern.MatchString(value) {
				return nil, 0, errRequest
			}
			values.Set(key, strings.ToLower(value))
		case slices.Contains(dates, key):
			if !inventory.ParseStockDate(value) {
				return nil, 0, errRequest
			}
		case slices.Contains(search, key):
			if !utf8.ValidString(value) || utf8.RuneCountInString(value) > 120 || strings.ContainsFunc(value, unicode.IsControl) {
				return nil, 0, errRequest
			}
			values.Set(key, inventory.CleanStockSearch(value))
		case slices.Contains(enums[key], value):
		case key == "warning_days" && enums["expiry_status"] != nil:
			days, e := strconv.Atoi(value)
			if e != nil || days < 0 || days > 366 {
				return nil, 0, errRequest
			}
		default:
			return nil, 0, errRequest
		}
	}
	return values, limit, nil
}

func dateRange(q url.Values, from, to string) bool {
	return q.Get(from) == "" || q.Get(to) == "" || q.Get(from) <= q.Get(to)
}

func (api inventoryRoutes) overview(w http.ResponseWriter, r *http.Request, actor, _ string) error {
	q, limit, err := stockQuery(r.URL.RawQuery, []string{"batch_id", "category_id", "brand_id", "supplier_id", "location_id"},
		[]string{"received_from", "received_to", "expiry_from", "expiry_to", "updated_from", "updated_to"},
		map[string][]string{"stock_status": {"out", "low", "in_stock", "inactive"},
			"expiry_status": {"undated", "expired", "near", "future"}}, "q")
	if err != nil || !dateRange(q, "received_from", "received_to") || !dateRange(q, "expiry_from", "expiry_to") ||
		!dateRange(q, "updated_from", "updated_to") {
		return errRequest
	}
	params := inventory.OverviewQuery{
		Search: q.Get("q"), Batch: q.Get("batch_id"), Category: q.Get("category_id"), Brand: q.Get("brand_id"),
		Supplier: q.Get("supplier_id"), Location: q.Get("location_id"), Status: q.Get("stock_status"),
		ExpiryStatus: q.Get("expiry_status"), ReceivedFrom: q.Get("received_from"), ReceivedTo: q.Get("received_to"),
		ExpiryFrom: q.Get("expiry_from"), ExpiryTo: q.Get("expiry_to"), UpdatedFrom: q.Get("updated_from"),
		UpdatedTo: q.Get("updated_to"), Cursor: q.Get("cursor"), Limit: limit, WarningDays: inventory.DefaultWarningDays, Actor: actor,
		UseWarningPreference: !q.Has("warning_days"),
	}
	if q.Has("warning_days") {
		params.WarningDays, _ = strconv.Atoi(q.Get("warning_days"))
	}
	if id := r.PathValue("id"); id != "" {
		if !idPattern.MatchString(id) {
			return errRequest
		}
		params.Product = id
		out, err := api.OverviewDetails(r.Context(), params)
		if err == nil {
			writeJSON(w, http.StatusOK, out)
		}
		return err
	}
	out, err := api.Overview(r.Context(), params)
	if err == nil {
		writeJSON(w, http.StatusOK, out)
	}
	return err
}

func (api inventoryRoutes) movements(w http.ResponseWriter, r *http.Request, _, _ string) error {
	q, limit, err := stockQuery(r.URL.RawQuery, []string{"product_id", "batch_id", "location_id", "movement_id"},
		[]string{"from", "to"}, map[string][]string{"type": {"opening", "receipt", "adjustment", "loss", "sale", "return"}},
		"q", "reference")
	if err != nil || !dateRange(q, "from", "to") {
		return errRequest
	}
	out, err := api.Movements(r.Context(), inventory.MovementQuery{
		Search: q.Get("q"), Product: q.Get("product_id"), Batch: q.Get("batch_id"), Location: q.Get("location_id"),
		Type: q.Get("type"), From: q.Get("from"), To: q.Get("to"), Reference: q.Get("reference"),
		Movement: q.Get("movement_id"), Cursor: q.Get("cursor"), Limit: limit,
	})
	if err == nil {
		writeJSON(w, http.StatusOK, out)
	}
	return err
}

func (api inventoryRoutes) adjustment(w http.ResponseWriter, r *http.Request, actor, trace string) error {
	data, err := readJSON(w, r, 8192, "kind", "batch_id", "location_id", "condition", "quantity", "expected_quantity",
		"reason", "notes", "original_movement_id", "revision")
	var input inventory.AdjustmentInput
	if err != nil || !required(data, "kind", &input.Kind) || !required(data, "reason", &input.Reason) ||
		!readReceiptStrings(data, map[string]*string{
			"batch_id": &input.Batch, "location_id": &input.Location, "condition": &input.Condition, "quantity": &input.Quantity,
			"expected_quantity": &input.Expected, "reason": &input.Reason, "notes": &input.Notes,
			"original_movement_id": &input.Original, "revision": &input.Revision,
		}) {
		return errRequest
	}
	if strings.HasSuffix(r.URL.Path, "/preview") {
		out, err := api.PreviewAdjustment(r.Context(), input)
		if err == nil {
			writeJSON(w, http.StatusOK, out)
		}
		return err
	}
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !idPattern.MatchString(keys[0]) {
		return errRequest
	}
	out, replay, err := api.PostAdjustment(r.Context(), actor, trace, strings.ToLower(keys[0]), input)
	if err == nil {
		status := http.StatusCreated
		if replay {
			status = http.StatusOK
		}
		writeJSON(w, status, out)
	}
	return err
}
