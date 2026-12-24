package httpapi

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/settings"
)

type administrationRoutes struct {
	settings  settings.Service
	suppliers catalogue.Suppliers
}

type adminHandler func(http.ResponseWriter, *http.Request, string, string) error

func (api identityRoutes) protected(next adminHandler) http.HandlerFunc {
	return api.route(func(w http.ResponseWriter, r *http.Request, requestID string) error {
		profile, err := api.service.Profile(r.Context(), api.token(r), requestID)
		if err != nil {
			return err
		}
		return next(w, r, profile.AdminID, requestID)
	})
}

func registerAdministration(mux *http.ServeMux, db *sql.DB, identityAPI identityRoutes) {
	api := administrationRoutes{settings.New(db), catalogue.NewSuppliers(db)}
	mux.HandleFunc("GET /api/v1/settings/fields", identityAPI.protected(api.getFields))
	mux.HandleFunc("PATCH /api/v1/settings/fields", identityAPI.protected(api.updateFields))
	mux.HandleFunc("GET /api/v1/settings/languages", identityAPI.protected(api.getLanguages))
	mux.HandleFunc("PATCH /api/v1/settings/languages", identityAPI.protected(api.updateLanguages))
	mux.HandleFunc("GET /api/v1/suppliers", identityAPI.protected(api.listSuppliers))
	mux.HandleFunc("POST /api/v1/suppliers", identityAPI.protected(api.saveSupplier))
	mux.HandleFunc("GET /api/v1/suppliers/lookup", identityAPI.protected(api.lookupSuppliers))
	mux.HandleFunc("GET /api/v1/suppliers/{id}", identityAPI.protected(api.getSupplier))
	mux.HandleFunc("PATCH /api/v1/suppliers/{id}", identityAPI.protected(api.saveSupplier))
}

var revisionPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var idPattern = regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$`)

// Required rejects both null and absent values.
func required[T any](data map[string]json.RawMessage, key string, value *T) bool {
	var decoded *T
	if json.Unmarshal(data[key], &decoded) != nil || decoded == nil {
		return false
	}
	*value = *decoded
	return true
}

func (api administrationRoutes) getFields(w http.ResponseWriter, r *http.Request, _, _ string) error {
	out, err := api.settings.Fields(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (api administrationRoutes) updateFields(w http.ResponseWriter, r *http.Request, actor, requestID string) error {
	data, err := readJSON(w, r, 24*1024, "revision", "changes")
	var revision string
	var items []json.RawMessage
	if err != nil || !required(data, "revision", &revision) || !revisionPattern.MatchString(revision) ||
		!required(data, "changes", &items) || len(items) > 170 {
		return errRequest
	}
	changes := make([]settings.FieldChange, 0, len(items))
	for _, item := range items {
		fields, err := parseObject(bytes.NewReader(item), "key", "enabled")
		var change settings.FieldChange
		if err != nil || !required(fields, "key", &change.Key) || !required(fields, "enabled", &change.Enabled) {
			return errRequest
		}
		changes = append(changes, change)
	}
	out, err := api.settings.UpdateFields(r.Context(), actor, requestID, revision, changes)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (api administrationRoutes) getLanguages(w http.ResponseWriter, r *http.Request, _, _ string) error {
	out, err := api.settings.Languages(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (api administrationRoutes) updateLanguages(w http.ResponseWriter, r *http.Request, actor, requestID string) error {
	data, err := readJSON(w, r, 8192, "revision", "default_language", "english_enabled", "sinhala_enabled", "tamil_enabled")
	var in settings.Languages
	if err != nil || !required(data, "revision", &in.Revision) || !revisionPattern.MatchString(in.Revision) ||
		!required(data, "default_language", &in.Default) || !required(data, "english_enabled", &in.English) ||
		!required(data, "sinhala_enabled", &in.Sinhala) || !required(data, "tamil_enabled", &in.Tamil) {
		return errRequest
	}
	out, err := api.settings.UpdateLanguages(r.Context(), actor, requestID, in)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func supplierFilter(r *http.Request, lookup bool) (catalogue.Filter, error) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return catalogue.Filter{}, errRequest
	}
	out := catalogue.Filter{Limit: 30}
	for key, values := range query {
		if len(values) != 1 {
			return out, errRequest
		}
		value := values[0]
		switch key {
		case "q":
			if !utf8.ValidString(value) || utf8.RuneCountInString(value) > 120 || strings.ContainsRune(value, 0) {
				return out, errRequest
			}
			out.Query = value
		case "status":
			if lookup || (value != "active" && value != "inactive") {
				return out, errRequest
			}
			out.Status = value
		case "cursor":
			if !idPattern.MatchString(value) {
				return out, errRequest
			}
			out.Cursor = &value
		case "limit":
			limit, err := strconv.Atoi(value)
			if err != nil || limit < 1 || limit > 100 {
				return out, errRequest
			}
			out.Limit = limit
		default:
			return out, errRequest
		}
	}
	return out, nil
}

func (api administrationRoutes) listSuppliers(w http.ResponseWriter, r *http.Request, _, _ string) error {
	filter, err := supplierFilter(r, false)
	if err != nil {
		return err
	}
	out, err := api.suppliers.List(r.Context(), filter)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (api administrationRoutes) lookupSuppliers(w http.ResponseWriter, r *http.Request, _, _ string) error {
	filter, err := supplierFilter(r, true)
	if err != nil {
		return err
	}
	out, err := api.suppliers.Lookup(r.Context(), filter)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (api administrationRoutes) getSupplier(w http.ResponseWriter, r *http.Request, _, _ string) error {
	id := r.PathValue("id")
	if !idPattern.MatchString(id) {
		return errRequest
	}
	out, err := api.suppliers.Get(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (api administrationRoutes) saveSupplier(w http.ResponseWriter, r *http.Request, actor, requestID string) error {
	allowed := []string{"supplier_name", "company_name", "contact_person", "phone_number", "alternative_phone_number",
		"email_address", "street_address", "city", "supplier_status", "notes", "confirm_duplicate"}
	id, revision, status := r.PathValue("id"), "", http.StatusCreated
	if r.Method == http.MethodPatch {
		allowed = append(allowed, "revision")
		if !idPattern.MatchString(id) {
			return errRequest
		}
		status = http.StatusOK
	}
	data, err := readJSON(w, r, 24*1024, allowed...)
	if err != nil {
		return err
	}
	if id != "" && (!required(data, "revision", &revision) || !revisionPattern.MatchString(revision)) {
		return errRequest
	}
	var confirmed bool
	if _, supplied := data["confirm_duplicate"]; supplied && !required(data, "confirm_duplicate", &confirmed) {
		return errRequest
	}
	delete(data, "revision")
	delete(data, "confirm_duplicate")
	changes := make(map[string]string, len(data))
	for key := range data {
		var value string
		if !required(data, key, &value) {
			return errRequest
		}
		changes[key] = value
	}
	if len(changes) == 0 && id != "" {
		return errRequest
	}
	out, err := api.suppliers.Save(r.Context(), actor, requestID, id, revision, changes, confirmed)
	if err != nil {
		return err
	}
	writeJSON(w, status, out)
	return nil
}
