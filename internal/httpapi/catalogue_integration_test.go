//go:build integration

package httpapi_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"image"
	"image/png"
	"net/http"
	"net/url"
	"testing"

	"herathsuperpos/backend/internal/catalogue"
	"herathsuperpos/backend/internal/identity"
	"herathsuperpos/backend/internal/settings"
)

func catalogueSession(t *testing.T, f identityFixture) *http.Cookie {
	t.Helper()
	password := rand.Text()
	if err := identity.AddAdmin(t.Context(), f.owner, "catalogue.demo", "Synthetic Admin", password, true); err != nil {
		t.Fatal(err)
	}
	return f.login(t, "catalogue.demo", password, nil).Cookie
}

func TestCatalogueProducts(t *testing.T) {
	f := testIdentity(t)
	cookie := catalogueSession(t, f)
	call := func(method, path string, body any, status int, out any) string {
		t.Helper()
		return adminRequest(t, f, cookie, method, path, body, status, out)
	}
	adminRequest(t, f, nil, "GET", "/products", nil, 401, nil)
	f.request(t, "POST", "/products", "https://wrong.example", cookie, map[string]any{}, 403)
	const list = "/products"
	var quote map[string]string
	call("POST", list+"/price-preview", map[string]string{"unit_selling_price": "350.00", "offer_rate": "10"}, 200, &quote)
	if quote["unit_billing_price"] != "315.00" {
		t.Fatalf("preview price = %v", quote)
	}

	code := "0000000000101"
	var deeper, product catalogue.Product
	call("POST", list, map[string]string{"sku": "0102", "product_name_english": "Name contains " + code, "unit_of_measure": "kg",
		"unit_selling_price": "400", "minimum_stock_quantity": "0.750001"}, 201, &deeper)
	call("POST", list, map[string]string{"sku": "000101", "barcode": code, "product_name_english": "Cartons",
		"product_name_sinhala": "පෙට්ටි", "product_name_tamil": "பெட்டிகள்", "unit_of_measure": "piece",
		"unit_selling_price": "350.00", "offer_rate": "10", "product_status": "active"}, 201, &product)
	if product.Barcode == nil || *product.Barcode != code || product.Billing == nil || *product.Billing != "315.00" ||
		product.Available == nil || *product.Available != "0.000000" || *product.StockStatus != "out" || product.NearestExpiry != nil {
		t.Fatalf("unexpected zero-stock product: %#v", product)
	}
	if got := call("POST", list, map[string]string{"sku": "000101", "product_name_english": "Duplicate", "unit_of_measure": "piece", "unit_selling_price": "10"}, 409, nil); got != "duplicate_catalogue_field" {
		t.Fatalf("duplicate SKU code: %s", got)
	}
	if got := call("POST", list, map[string]string{"sku": "000109", "barcode": code, "product_name_english": "Duplicate", "unit_of_measure": "piece", "unit_selling_price": "10"}, 409, nil); got != "duplicate_catalogue_field" {
		t.Fatalf("duplicate barcode code: %s", got)
	}
	var page catalogue.ProductPage
	query := list + "?limit=1&q=" + code
	call("GET", query, nil, 200, &page)
	if page.Total != 2 || len(page.Items) != 1 || page.Items[0].ID != product.ID || page.Next == nil {
		t.Fatalf("exact barcode must rank first with a cursor and full total: %#v", page)
	}
	call("GET", query+"&cursor="+url.QueryEscape(*page.Next), nil, 200, &page)
	if page.Total != 2 || len(page.Items) != 1 || page.Items[0].ID != deeper.ID || page.Next != nil {
		t.Fatalf("ranked cursor omitted the partial match: %#v", page)
	}
	for _, search := range []string{"පෙට්ටි", "பெட்டிகள்", "000101"} {
		call("GET", list+"?stock_status=out&q="+url.QueryEscape(search), nil, 200, &page)
		if page.Total != 1 || page.Items[0].ID != product.ID {
			t.Fatalf("search %q did not find the SKU", search)
		}
	}
	call("GET", list+"?status=inactive&stock_status=inactive", nil, 200, &page)
	if page.Total != 1 || page.Items[0].ID != deeper.ID {
		t.Fatal("inactive filter returned the wrong product")
	}

	path := list + "/" + product.ID
	for _, change := range []map[string]string{
		{"minimum_stock_quantity": "1.5"}, {"offer_rate": "100.0001"}, {"unit_selling_price": "-1"},
		{"unit_selling_price": "2.001"}, {"minimum_stock_quantity": "0.0000001"},
	} {
		change["revision"] = product.Revision
		call("PATCH", path, change, 422, nil)
	}
	call("PATCH", path, map[string]any{"revision": product.Revision, "available_stock": "99"}, 400, nil)
	call("PATCH", path, map[string]any{"revision": product.Revision, "on_hand": "99"}, 400, nil)
	call("PATCH", path, map[string]any{"revision": product.Revision, "unit_selling_price": 100}, 400, nil)
	var saved catalogue.Product
	call("PATCH", path, map[string]string{"revision": product.Revision, "offer_rate": "0"}, 200, &saved)
	call("PATCH", path, map[string]string{"revision": product.Revision, "offer_rate": "5"}, 409, nil)

	var fields settings.Fields
	call("GET", "/settings/fields", nil, 200, &fields)
	call("PATCH", "/settings/fields", map[string]any{"revision": fields.Revision, "changes": []map[string]any{
		{"key": "barcode", "enabled": false}, {"key": "unit_selling_price", "enabled": false},
	}}, 200, nil)
	var masked catalogue.Product
	call("GET", path, nil, 200, &masked)
	if masked.Barcode != nil || masked.List != nil || masked.Billing == nil || *masked.Billing != "350.00" {
		t.Fatal("hidden catalogue values leaked or price calculation changed")
	}
	call("GET", list+"?q="+code, nil, 200, &page)
	if page.Total != 1 || page.Items[0].ID != deeper.ID {
		t.Fatal("hidden barcode matched search")
	}
	call("PATCH", path, map[string]string{"revision": saved.Revision, "barcode": "0"}, 422, nil)
	call("PATCH", path, map[string]string{"revision": saved.Revision, "offer_rate": "10"}, 200, &saved)
	var storedBarcode string
	if err := f.owner.QueryRow("SELECT barcode FROM products WHERE product_id = $1", product.ID).Scan(&storedBarcode); err != nil || storedBarcode != code {
		t.Fatalf("hidden barcode was lost: %q, %v", storedBarcode, err)
	}

	// The isolated fixture supplies only the ledger shape needed to verify the movement guard.
	if _, err := f.owner.Exec(`CREATE TABLE stock_movements (product_id uuid REFERENCES products);
		GRANT SELECT ON stock_movements TO superpos_app`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.owner.Exec("INSERT INTO stock_movements VALUES ($1)", product.ID); err != nil {
		t.Fatal(err)
	}
	call("GET", path, nil, 200, &masked)
	if !masked.UnitLocked {
		t.Fatal("product with a movement did not report its locked unit")
	}
	if got := call("PATCH", path, map[string]string{"revision": saved.Revision, "unit_of_measure": "kg"}, 409, nil); got != "product_unit_locked" {
		t.Fatalf("unit change code: %s", got)
	}
	t.Log("T04 leading-zero codes, duplicate conflicts, exact ranking, zero stock, offer preview, precision and movement lock")
}

func TestCatalogueClassificationsAndImages(t *testing.T) {
	f := testIdentity(t)
	cookie := catalogueSession(t, f)
	call := func(method, path string, body any, status int, out any) string {
		t.Helper()
		return adminRequest(t, f, cookie, method, path, body, status, out)
	}
	var source, target, brand catalogue.Classification
	call("POST", "/categories", map[string]string{"category_name_english": "  Dry   Goods "}, 201, &source)
	call("POST", "/categories", map[string]string{"category_name_english": "dry goods"}, 409, nil)
	call("POST", "/categories", map[string]string{"category_name_tamil": "உணவு"}, 201, &target)
	call("POST", "/brands", map[string]string{"brand_name": "Example Brand"}, 201, &brand)
	call("POST", "/brands", map[string]string{"brand_name": "  EXAMPLE  BRAND  "}, 409, nil)
	var supplier catalogue.Supplier
	call("POST", "/suppliers", map[string]string{"company_name": "Example Supplier", "phone_number": "0712345678"}, 201, &supplier)

	imageData := func(width int) string {
		t.Helper()
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, width, 1))); err != nil {
			t.Fatal(err)
		}
		return base64.StdEncoding.EncodeToString(append(buf.Bytes(), []byte("discard test metadata")...))
	}

	body := map[string]string{"sku": "00100", "unit_of_measure": "piece", "unit_selling_price": "99",
		"product_name_english": "Sample", "category_id": source.ID, "brand_id": brand.ID, "supplier_id": supplier.ID,
		"product_image": imageData(2049)}
	call("POST", "/products", body, 422, nil)
	body["product_image"] = base64.StdEncoding.EncodeToString([]byte("<svg><script/></svg>"))
	call("POST", "/products", body, 422, nil)
	body["product_image"] = imageData(1)
	var product catalogue.Product
	call("POST", "/products", body, 201, &product)
	if product.ImageURL == nil {
		t.Fatal("product image missing")
	}
	var matches catalogue.ProductPage
	call("GET", "/products?category_id="+source.ID+"&brand_id="+brand.ID, nil, 200, &matches)
	if matches.Total != 1 || matches.Items[0].ID != product.ID {
		t.Fatal("combined classification filters did not find the product")
	}
	call("GET", "/products?category_id="+target.ID+"&brand_id="+brand.ID, nil, 200, &matches)
	if matches.Total != 0 {
		t.Fatal("product matched an unrelated category")
	}
	adminRequest(t, f, nil, "GET", "/products/"+product.ID+"/image", nil, 401, nil)
	req, err := http.NewRequestWithContext(t.Context(), "GET", f.server.URL+*product.ImageURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("image response: HTTP %d, content-type %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if picture, err := png.Decode(resp.Body); err != nil || picture.Bounds().Dx() != 1 {
		t.Fatalf("served image was invalid: %v", err)
	}

	call("PATCH", "/suppliers/"+supplier.ID, map[string]string{"revision": supplier.Revision, "supplier_status": "inactive"}, 200, nil)
	body["sku"] = "00101"
	call("POST", "/products", body, 422, nil)
	path := "/products/" + product.ID
	var saved catalogue.Product
	call("PATCH", path, map[string]string{"revision": product.Revision, "description_english": "Changed"}, 200, &saved)
	if saved.SupplierID == nil || *saved.SupplierID != supplier.ID {
		t.Fatal("deactivation changed the historical preferred supplier")
	}
	if got := call("DELETE", "/brands/"+brand.ID, map[string]string{"revision": brand.Revision}, 409, nil); got != "classification_referenced" {
		t.Fatalf("delete brand conflict: %s", got)
	}

	category := "/categories/" + source.ID
	reassign := category + "/reassignment"
	var preview catalogue.Reassignment
	call("GET", reassign+"?target_id="+target.ID, nil, 200, &preview)
	if preview.Total != 1 {
		t.Fatalf("preview counted %d products", preview.Total)
	}
	firstRevision := preview.Revision
	call("PATCH", category, map[string]string{"revision": source.Revision, "category_name_english": "Pantry staples"}, 200, &source)
	call("GET", path, nil, 200, &saved)
	if saved.CategoryID == nil || *saved.CategoryID != source.ID || saved.Category == nil ||
		saved.Category.English == nil || *saved.Category.English != "Pantry staples" {
		t.Fatal("renaming the category did not preserve the product reference")
	}
	call("POST", reassign, map[string]string{"revision": firstRevision, "target_id": target.ID}, 409, nil)
	call("DELETE", category, map[string]string{"revision": source.Revision}, 409, nil)
	call("GET", reassign+"?target_id="+target.ID, nil, 200, &preview)
	call("POST", reassign, map[string]string{"revision": preview.Revision, "target_id": target.ID}, 200, &preview)
	call("GET", path, nil, 200, &saved)
	if saved.CategoryID == nil || *saved.CategoryID != target.ID || preview.Total != 1 {
		t.Fatal("reassignment did not preserve the product on the target classification")
	}
	call("DELETE", category, map[string]string{"revision": source.Revision}, 204, nil)
	call("PATCH", path, map[string]string{"revision": saved.Revision, "product_image": ""}, 200, &saved)
	call("GET", path+"/image", nil, 404, nil)

	// A failed audit must also roll back the catalogue write.
	if _, err := f.owner.Exec(`ALTER TABLE audit_events ADD CONSTRAINT force_catalogue_audit_failure
		CHECK (action <> 'brand_created') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	call("POST", "/brands", map[string]string{"brand_name": "Rollback example"}, 503, nil)
	var directory catalogue.DirectoryPage
	call("GET", "/brands?q=Rollback", nil, 200, &directory)
	if directory.Total != 0 {
		t.Fatal("brand was persisted after a failed audit")
	}
	t.Log("T03 category rename, restricted deletion, stale and confirmed reassignment, retained inactive supplier and managed image")
}

func TestCatalogueBrandTranslations(t *testing.T) {
	f := testIdentity(t)
	cookie := catalogueSession(t, f)
	call := func(method, path string, body any, status int, out any) string {
		t.Helper()
		return adminRequest(t, f, cookie, method, path, body, status, out)
	}
	const sinhala, tamil = "නිදසුන් නාමය", "மாதிரி பெயர்"
	var brand catalogue.Classification
	call("POST", "/brands", map[string]string{"brand_name": "Example Brand",
		"brand_name_sinhala": sinhala, "brand_name_tamil": tamil}, 201, &brand)
	for _, label := range []string{"Example Brand", sinhala, tamil} {
		var page catalogue.DirectoryPage
		call("GET", "/brands?q="+url.QueryEscape(label), nil, 200, &page)
		if page.Total != 1 || page.Items[0].ID != brand.ID || page.Items[0].BrandSinhala == nil ||
			*page.Items[0].BrandSinhala != sinhala || page.Items[0].BrandTamil == nil || *page.Items[0].BrandTamil != tamil {
			t.Fatalf("brand search and read-back for %q: %#v", label, page)
		}
	}
	if got := call("POST", "/brands", map[string]string{"brand_name": "Different Brand",
		"brand_name_sinhala": " නිදසුන්   නාමය "}, 409, nil); got != "duplicate_catalogue_field" {
		t.Fatalf("normalized brand translation conflict: %s", got)
	}
	call("POST", "/brands", map[string]string{"brand_name_tamil": "மாற்றுப் பெயர்"}, 422, nil)
	var product catalogue.Product
	call("POST", "/products", map[string]string{"sku": "000105", "brand_id": brand.ID,
		"product_name_english": "Example Product", "unit_of_measure": "piece", "unit_selling_price": "10"}, 201, &product)
	if product.Brand == nil || *product.Brand != "Example Brand" || product.BrandLabels == nil ||
		product.BrandLabels.Sinhala == nil || *product.BrandLabels.Sinhala != sinhala ||
		product.BrandLabels.Tamil == nil || *product.BrandLabels.Tamil != tamil {
		t.Fatalf("product lost brand labels: %#v", product)
	}
	brandPath := "/brands/" + brand.ID
	var updated catalogue.Classification
	call("PATCH", brandPath, map[string]string{"revision": brand.Revision, "brand_name_tamil": ""}, 200, &updated)
	if updated.BrandTamil != nil || updated.BrandSinhala == nil || *updated.BrandSinhala != sinhala {
		t.Fatal("clearing one translation changed the other label")
	}
	call("PATCH", brandPath, map[string]string{"revision": brand.Revision, "brand_name_tamil": tamil}, 409, nil)

	var settingsFields settings.Fields
	call("GET", "/settings/fields", nil, 200, &settingsFields)
	call("PATCH", "/settings/fields", map[string]any{"revision": settingsFields.Revision,
		"changes": []map[string]any{{"key": "brand_name", "enabled": false}}}, 200, nil)
	call("PATCH", brandPath, map[string]string{"revision": updated.Revision, "brand_name_tamil": tamil}, 422, nil)
	productPath := "/products/" + product.ID
	var hidden catalogue.Product
	call("GET", productPath, nil, 200, &hidden)
	if hidden.Brand != nil || hidden.BrandLabels != nil {
		t.Fatal("hidden brand labels were returned")
	}
	var hiddenDirectory catalogue.DirectoryPage
	call("GET", "/brands?q="+url.QueryEscape(sinhala), nil, 200, &hiddenDirectory)
	if hiddenDirectory.Total != 0 {
		t.Fatal("hidden brand names matched search")
	}
}
