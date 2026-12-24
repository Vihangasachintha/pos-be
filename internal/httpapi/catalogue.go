package httpapi

import (
	"database/sql"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"herathsuperpos/backend/internal/catalogue"
)

type catalogueRoutes struct{ catalogue.Catalogue }

func registerCatalogue(mux *http.ServeMux, db *sql.DB, auth identityRoutes, images catalogue.ImageStore) {
	api := catalogueRoutes{catalogue.New(db, images)}
	handle := func(pattern string, handler adminHandler) {
		mux.HandleFunc(pattern, auth.protected(handler))
	}
	handle("GET /api/v1/products", api.listProducts)
	handle("POST /api/v1/products", api.saveProduct)
	handle("POST /api/v1/products/price-preview", api.pricePreview)
	handle("GET /api/v1/products/{id}", api.getProduct)
	handle("PATCH /api/v1/products/{id}", api.saveProduct)
	handle("GET /api/v1/products/{id}/image", api.productImage)
	for path, directory := range map[string]catalogue.Directory{"categories": catalogue.Categories, "brands": catalogue.Brands} {
		base := "/api/v1/" + path
		handle("GET "+base, api.listDirectory(directory))
		handle("POST "+base, api.saveClassification(directory))
		handle("PATCH "+base+"/{id}", api.saveClassification(directory))
		handle("DELETE "+base+"/{id}", api.deleteClassification(directory))
		handle("GET "+base+"/{id}/reassignment", api.reassignment(directory))
		handle("POST "+base+"/{id}/reassignment", api.reassignment(directory))
	}
}

func (api catalogueRoutes) listProducts(w http.ResponseWriter, r *http.Request, _, _ string) error {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return errRequest
	}
	filter := catalogue.ProductFilter{Limit: 30}
	for key, value := range values {
		if len(value) != 1 {
			return errRequest
		}
		switch key {
		case "q":
			filter.Query = value[0]
			if !utf8.ValidString(filter.Query) || utf8.RuneCountInString(filter.Query) > 120 ||
				strings.ContainsFunc(filter.Query, unicode.IsControl) {
				return errRequest
			}
		case "status":
			filter.Status = value[0]
			if filter.Status != "active" && filter.Status != "inactive" {
				return errRequest
			}
		case "stock_status":
			filter.StockStatus = value[0]
			switch filter.StockStatus {
			case "out", "inactive", "low", "in_stock":
			default:
				return errRequest
			}
		case "category_id", "brand_id":
			if !idPattern.MatchString(value[0]) {
				return errRequest
			}
			if key == "category_id" {
				filter.Category = value[0]
			} else {
				filter.Brand = value[0]
			}
		case "cursor":
			rank, id, ok := strings.Cut(value[0], ":")
			if !ok || (rank != "0" && rank != "1") || !idPattern.MatchString(id) {
				return errRequest
			}
			filter.Cursor = value[0]
		case "limit":
			filter.Limit, err = strconv.Atoi(value[0])
			if err != nil || filter.Limit < 1 || filter.Limit > 100 {
				return errRequest
			}
		default:
			return errRequest
		}
	}
	out, err := api.Products(r.Context(), filter)
	if err == nil {
		writeJSON(w, http.StatusOK, out)
	}
	return err
}

func (api catalogueRoutes) getProduct(w http.ResponseWriter, r *http.Request, _, _ string) error {
	id := r.PathValue("id")
	if !idPattern.MatchString(id) {
		return errRequest
	}
	out, err := api.Product(r.Context(), id)
	if err == nil {
		writeJSON(w, http.StatusOK, out)
	}
	return err
}

func catalogueChanges(w http.ResponseWriter, r *http.Request, maxBytes int64, allowed ...string) (map[string]string, string, int, error) {
	id, revision, status := r.PathValue("id"), "", http.StatusCreated
	if id != "" {
		if !idPattern.MatchString(id) {
			return nil, "", 0, errRequest
		}
		allowed = append(allowed, "revision")
		status = http.StatusOK
	}
	data, err := readJSON(w, r, maxBytes, allowed...)
	if err != nil {
		return nil, "", 0, err
	}
	if id != "" && (!required(data, "revision", &revision) || !revisionPattern.MatchString(revision)) {
		return nil, "", 0, errRequest
	}
	delete(data, "revision")
	changes := make(map[string]string, len(data))
	for key := range data {
		var value string
		if !required(data, key, &value) {
			return nil, "", 0, errRequest
		}
		changes[key] = value
	}
	if r.Method != http.MethodDelete && len(changes) == 0 {
		return nil, "", 0, errRequest
	}
	return changes, revision, status, nil
}

func (api catalogueRoutes) saveProduct(w http.ResponseWriter, r *http.Request, actor, requestID string) error {
	changes, revision, status, err := catalogueChanges(w, r, 3*1024*1024,
		"sku", "barcode", "product_name_english", "product_name_sinhala", "product_name_tamil",
		"category_id", "brand_id", "supplier_id", "unit_of_measure", "unit_selling_price", "offer_rate",
		"minimum_stock_quantity", "description_english", "description_sinhala", "description_tamil",
		"product_image", "product_status")
	if err != nil {
		return err
	}
	for _, key := range []string{"category_id", "brand_id", "supplier_id"} {
		changesValue, ok := changes[key]
		if ok && changesValue != "" {
			if !idPattern.MatchString(changesValue) {
				return errRequest
			}
			changes[key] = strings.ToLower(changesValue)
		}
	}
	out, err := api.SaveProduct(r.Context(), actor, requestID, r.PathValue("id"), revision, changes)
	if err == nil {
		writeJSON(w, status, out)
	}
	return err
}

func (api catalogueRoutes) pricePreview(w http.ResponseWriter, r *http.Request, _, _ string) error {
	input, err := readJSON(w, r, 8192, "product_id", "unit_selling_price", "offer_rate")
	if err != nil {
		return err
	}
	var id string
	values := map[string]string{}
	for key := range input {
		var value string
		if !required(input, key, &value) {
			return errRequest
		}
		if key == "product_id" {
			if !idPattern.MatchString(value) {
				return errRequest
			}
			id = value
		} else {
			values[key] = value
		}
	}
	price, err := api.PreviewPrice(r.Context(), id, values)
	if err == nil {
		writeJSON(w, http.StatusOK, map[string]string{"unit_billing_price": price})
	}
	return err
}

func (api catalogueRoutes) productImage(w http.ResponseWriter, r *http.Request, _, _ string) error {
	id := r.PathValue("id")
	if !idPattern.MatchString(id) {
		return errRequest
	}
	file, err := api.ProductImage(r.Context(), id)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "image/png")
	http.ServeContent(w, r, "product.png", info.ModTime(), file)
	return nil
}

func (api catalogueRoutes) listDirectory(d catalogue.Directory) adminHandler {
	return func(w http.ResponseWriter, r *http.Request, _, _ string) error {
		filter, err := supplierFilter(r, true)
		if err != nil {
			return err
		}
		out, err := api.Directory(r.Context(), d, filter)
		if err == nil {
			writeJSON(w, http.StatusOK, out)
		}
		return err
	}
}

func (api catalogueRoutes) saveClassification(d catalogue.Directory) adminHandler {
	return func(w http.ResponseWriter, r *http.Request, actor, requestID string) error {
		changes, revision, status, err := catalogueChanges(w, r, 8192, d.ClassificationFields()...)
		if err != nil {
			return err
		}
		out, err := api.SaveClassification(r.Context(), d, actor, requestID, r.PathValue("id"), revision, changes)
		if err == nil {
			writeJSON(w, status, out)
		}
		return err
	}
}

func (api catalogueRoutes) deleteClassification(d catalogue.Directory) adminHandler {
	return func(w http.ResponseWriter, r *http.Request, actor, requestID string) error {
		_, revision, _, err := catalogueChanges(w, r, 8192)
		if err != nil {
			return err
		}
		if err := api.DeleteClassification(r.Context(), d, actor, requestID, r.PathValue("id"), revision); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}

func (api catalogueRoutes) reassignment(d catalogue.Directory) adminHandler {
	return func(w http.ResponseWriter, r *http.Request, actor, requestID string) error {
		id := r.PathValue("id")
		if !idPattern.MatchString(id) {
			return errRequest
		}
		if r.Method == http.MethodGet {
			values, err := url.ParseQuery(r.URL.RawQuery)
			target := values["target_id"]
			if err != nil || len(values) != 1 || len(target) != 1 || !idPattern.MatchString(target[0]) {
				return errRequest
			}
			out, err := api.PreviewReassignment(r.Context(), d, id, target[0])
			if err == nil {
				writeJSON(w, http.StatusOK, out)
			}
			return err
		}
		data, err := readJSON(w, r, 8192, "target_id", "revision")
		var target, revision string
		if err != nil || !required(data, "target_id", &target) || !idPattern.MatchString(target) ||
			!required(data, "revision", &revision) || !revisionPattern.MatchString(revision) {
			return errRequest
		}
		out, err := api.Reassign(r.Context(), d, actor, requestID, id, target, revision)
		if err == nil {
			writeJSON(w, http.StatusOK, out)
		}
		return err
	}
}
