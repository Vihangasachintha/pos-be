package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/identity"
	"herathsuperpos/backend/internal/inventory"
)

type identityRoutes struct {
	service *identity.Service
	origin  string
	secure  bool
}

func ValidateOrigin(origin string, allowLocalHTTP bool) error {
	raw, err := url.Parse(origin)
	if err != nil || raw.Hostname() == "" || origin != raw.Scheme+"://"+raw.Host || raw.User != nil {
		return errors.New("SUPERPOS_APP_ORIGIN must be one exact origin, without a path")
	}
	if raw.Scheme == "https" {
		return nil
	}
	host := raw.Hostname()
	if raw.Scheme == "http" && allowLocalHTTP &&
		(host == "localhost" || net.ParseIP(host).IsLoopback()) {
		return nil
	}
	return errors.New("SUPERPOS_APP_ORIGIN requires HTTPS, except for explicitly enabled loopback development")
}

func NewWithIdentity(db *sql.DB, service *identity.Service, origin string) http.Handler {
	return NewWithCatalogueImages(db, service, origin, ".data/product-images")
}

func NewWithCatalogueImages(db *sql.DB, service *identity.Service, origin, imageDirectory string) http.Handler {
	return newApplication(db, service, origin, imageDirectory, nil)
}

// NewWithSales enables the P11 development routes with an optional reviewed
// legacy ID crosswalk. The usual application constructor leaves posting disabled.
func NewWithSales(db *sql.DB, service *identity.Service, origin, imageDirectory string, legacy map[int64]string) http.Handler {
	return newApplication(db, service, origin, imageDirectory, func(mux *http.ServeMux, api identityRoutes) {
		registerSales(mux, db, api, legacy)
	})
}

func newApplication(db *sql.DB, service *identity.Service, origin, imageDirectory string,
	register func(*http.ServeMux, identityRoutes)) http.Handler {
	mux := newMux(db)
	api := identityRoutes{service: service, origin: origin, secure: strings.HasPrefix(origin, "https://")}
	mux.HandleFunc("POST /api/v1/sessions", api.route(api.signIn))
	mux.HandleFunc("DELETE /api/v1/sessions/current", api.route(api.signOut))
	mux.HandleFunc("GET /api/v1/me", api.route(api.getProfile))
	mux.HandleFunc("PATCH /api/v1/me", api.route(api.updateProfile))
	registerAdministration(mux, db, api)
	registerCatalogue(mux, db, api, catalogue.ImageStore{Directory: imageDirectory})
	registerInventory(mux, db, api)
	registerExpensesAndAlerts(mux, db, api)
	registerSalesReporting(mux, db, api, register == nil)
	registerDashboard(mux, db, api)
	if register != nil {
		register(mux, api)
	}
	return mux
}

type identityHandler func(http.ResponseWriter, *http.Request, string) error

func (api identityRoutes) route(next identityHandler) http.HandlerFunc {
	return api.routeWithErrors(next, writeIdentityError)
}

var errOrigin = errors.New("request origin denied")

func (api identityRoutes) routeWithErrors(next identityHandler, writeError func(http.ResponseWriter, string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		r = r.WithContext(ctx)
		id := identity.RequestID()
		w.Header().Set("X-Request-ID", id)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		origins := r.Header.Values("Origin")
		isRead := r.Method == http.MethodGet || r.Method == http.MethodHead
		if (!isRead || len(origins) != 0) && (len(origins) != 1 || origins[0] != api.origin) {
			if err := api.service.Deny(r.Context(), id, "origin_denied"); err != nil {
				writeError(w, id, err)
				return
			}
			writeError(w, id, errOrigin)
			return
		}
		if err := next(w, r, id); err != nil {
			writeError(w, id, err)
		}
	}
}

func (api identityRoutes) cookieName() string {
	if api.secure {
		return "__Host-superpos_session"
	}
	return "superpos_session"
}

func (api identityRoutes) token(r *http.Request) string {
	cookie, err := r.Cookie(api.cookieName())
	if err != nil {
		return ""
	}
	return cookie.Value
}

func (api identityRoutes) cookie(w http.ResponseWriter, token string, profile identity.Profile) {
	cookie := &http.Cookie{
		Name: api.cookieName(), Value: token, Path: "/", HttpOnly: true,
		Secure: api.secure, SameSite: http.SameSiteStrictMode, Expires: profile.SessionExpiresAt,
	}
	if token == "" {
		cookie.MaxAge = -1
	}
	http.SetCookie(w, cookie)
}

func (api identityRoutes) signIn(w http.ResponseWriter, r *http.Request, id string) error {
	data, err := readObject(w, r, "username", "password")
	if err != nil || data["username"] == nil || data["password"] == nil {
		return errRequest
	}
	username, password := *data["username"], *data["password"]
	if username == "" || password == "" || utf8.RuneCountInString(username) > 128 || utf8.RuneCountInString(password) > 256 {
		return errRequest
	}
	profile, token, err := api.service.SignIn(r.Context(), identity.SignIn{Username: username, Password: password}, api.token(r), id)
	if err != nil {
		return err
	}
	api.cookie(w, token, profile)
	writeJSON(w, http.StatusCreated, profile)
	return nil
}

func (api identityRoutes) signOut(w http.ResponseWriter, r *http.Request, id string) error {
	err := api.service.SignOut(r.Context(), api.token(r), id)
	if err == nil || errors.Is(err, identity.ErrSession) {
		api.cookie(w, "", identity.Profile{})
	}
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (api identityRoutes) getProfile(w http.ResponseWriter, r *http.Request, id string) error {
	profile, err := api.service.Profile(r.Context(), api.token(r), id)
	if err != nil {
		// A delayed denial for an old token must not clear a cookie just rotated in another tab.
		return err
	}
	writeJSON(w, http.StatusOK, profile)
	return nil
}

func (api identityRoutes) updateProfile(w http.ResponseWriter, r *http.Request, id string) error {
	data, err := readObject(w, r, "full_name", "email_address", "phone_number", "preferred_language",
		"current_password", "new_password")
	if err != nil {
		return err
	}
	patch := identity.ProfilePatch{
		FullName: data["full_name"], EmailAddress: data["email_address"], PhoneNumber: data["phone_number"],
		Language: data["preferred_language"], CurrentPassword: data["current_password"], NewPassword: data["new_password"],
	}
	if !patch.HasChanges() {
		return errRequest
	}
	profile, replacement, err := api.service.Update(r.Context(), api.token(r), id, patch)
	if err != nil {
		return err
	}
	if replacement != "" {
		api.cookie(w, replacement, profile)
	}
	writeJSON(w, http.StatusOK, profile)
	return nil
}

var errRequest = errors.New("invalid JSON request")

func readObject(w http.ResponseWriter, r *http.Request, allowed ...string) (map[string]*string, error) {
	data, err := readJSON(w, r, 8192, allowed...)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*string, len(data))
	for key := range data {
		var value string
		if !required(data, key, &value) {
			return nil, errRequest
		}
		out[key] = &value
	}
	return out, nil
}

func readJSON(w http.ResponseWriter, r *http.Request, limit int64, allowed ...string) (map[string]json.RawMessage, error) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return nil, errRequest
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil || !utf8.Valid(body) {
		return nil, errRequest
	}
	return parseObject(bytes.NewReader(body), allowed...)
}

func parseObject(body io.Reader, allowed ...string) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(body)
	first, err := decoder.Token()
	if err != nil || first != json.Delim('{') {
		return nil, errRequest
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, errRequest
		}
		name, ok := key.(string)
		if !ok || fields[name] != nil {
			return nil, errRequest
		}
		var value json.RawMessage
		if !slices.Contains(allowed, name) || decoder.Decode(&value) != nil {
			return nil, errRequest
		}
		fields[name] = value
	}
	if _, err = decoder.Token(); err != nil {
		return nil, errRequest
	}
	if _, err = decoder.Token(); err != io.EOF {
		return nil, errRequest
	}
	return fields, nil
}

type errorBody struct {
	Code            string `json:"code"`
	RequestID       string `json:"request_id"`
	Field           string `json:"field,omitempty"`
	RowIndex        *int   `json:"row_index,omitempty"`
	CurrentQuantity string `json:"current_quantity,omitempty"`
}

func writeIdentityError(w http.ResponseWriter, id string, err error) {
	status := http.StatusServiceUnavailable
	body := errorBody{Code: "unavailable", RequestID: id}
	var field identity.FieldError
	var invalid database.InvalidField
	var hidden database.HiddenField
	var duplicate catalogue.DuplicateField
	var receiptRow inventory.ReceiptRowError
	var staleStock inventory.StaleQuantity
	if errors.As(err, &receiptRow) {
		body.RowIndex = &receiptRow.Index
	}
	switch {
	case errors.Is(err, errOrigin):
		status, body.Code = http.StatusForbidden, "request_forbidden"
	case errors.Is(err, errRequest):
		status, body.Code = http.StatusBadRequest, "invalid_request"
	case errors.Is(err, identity.ErrCredentials):
		status, body.Code = http.StatusUnauthorized, "invalid_credentials"
	case errors.Is(err, identity.ErrSession):
		status, body.Code = http.StatusUnauthorized, "authentication_required"
	case errors.Is(err, identity.ErrReauthenticate):
		status, body.Code = http.StatusForbidden, "reauthentication_required"
	case errors.Is(err, identity.ErrRate):
		status, body.Code = http.StatusTooManyRequests, "too_many_attempts"
		w.Header().Set("Retry-After", strconv.Itoa(int(identity.RateWindow.Seconds())))
	case errors.As(err, &field):
		status, body.Code, body.Field = http.StatusUnprocessableEntity, "invalid_field", string(field)
	case errors.As(err, &invalid):
		status, body.Code, body.Field = http.StatusUnprocessableEntity, "invalid_field", string(invalid)
	case errors.As(err, &hidden):
		status, body.Code, body.Field = http.StatusUnprocessableEntity, "field_hidden", string(hidden)
	case errors.Is(err, database.ErrStale):
		status, body.Code = http.StatusConflict, "stale_revision"
	case errors.Is(err, database.ErrCommandKey):
		status, body.Code = http.StatusConflict, "command_key_conflict"
	case errors.As(err, &staleStock):
		status, body.Code, body.CurrentQuantity = http.StatusConflict, "stale_stock_quantity", staleStock.Current
	case errors.Is(err, inventory.ErrLocationRequired):
		status, body.Code = http.StatusConflict, "stock_location_required"
	case errors.Is(err, inventory.ErrInsufficientStock):
		status, body.Code = http.StatusConflict, "insufficient_stock"
	case errors.Is(err, inventory.ErrLedgerConflict):
		status, body.Code = http.StatusConflict, "stock_movement_conflict"
	case errors.Is(err, catalogue.ErrDuplicate):
		status, body.Code = http.StatusConflict, "possible_duplicate"
	case errors.As(err, &duplicate):
		status, body.Code, body.Field = http.StatusConflict, "duplicate_catalogue_field", string(duplicate)
	case errors.Is(err, catalogue.ErrReferenced):
		status, body.Code = http.StatusConflict, "classification_referenced"
	case errors.Is(err, catalogue.ErrUnitLocked):
		status, body.Code, body.Field = http.StatusConflict, "product_unit_locked", "unit_of_measure"
	case errors.Is(err, inventory.ErrDuplicateLocation):
		status, body.Code, body.Field = http.StatusConflict, "duplicate_stock_location", "storage_location"
	case errors.Is(err, inventory.ErrDefaultLocation):
		status, body.Code, body.Field = http.StatusConflict, "default_location_required", "location_status"
	case errors.Is(err, inventory.ErrOccupiedLocation):
		status, body.Code, body.Field = http.StatusConflict, "stock_location_occupied", "location_status"
	case errors.Is(err, inventory.ErrReceiptKey):
		status, body.Code = http.StatusConflict, "stock_receipt_key_conflict"
	case errors.Is(err, inventory.ErrAdjustmentKey):
		status, body.Code = http.StatusConflict, "stock_adjustment_key_conflict"
	case errors.Is(err, inventory.ErrSupplierInvoice):
		status, body.Code, body.Field = http.StatusConflict, "duplicate_supplier_invoice", "supplier_invoice_number"
	case errors.Is(err, inventory.ErrOpeningAfterStock):
		status, body.Code, body.Field = http.StatusConflict, "opening_stock_exists", "product_name"
	case errors.Is(err, inventory.ErrExpiredReceiptLot):
		status, body.Code, body.Field = http.StatusUnprocessableEntity, "expired_receipt_lot", "expiry_date"
	case errors.Is(err, database.ErrNotFound):
		status, body.Code = http.StatusNotFound, "not_found"
	default:
		if !errors.Is(err, context.Canceled) {
			slog.Warn("API operation unavailable", "request_id", id)
		}
	}
	writeJSON(w, status, body)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
