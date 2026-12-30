package catalogue

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"

	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/settings"
)

type Catalogue struct {
	db     *sql.DB
	images ImageStore
}

func New(db *sql.DB, images ImageStore) Catalogue { return Catalogue{db, images} }

var (
	ErrReferenced = errors.New("classification is referenced")
	ErrUnitLocked = errors.New("product unit is locked")
)

type DuplicateField string

func (e DuplicateField) Error() string { return "duplicate catalogue field: " + string(e) }

func catalogueWriteError(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	switch pg.ConstraintName {
	case "category_english_unique":
		return DuplicateField("category_name_english")
	case "category_sinhala_unique":
		return DuplicateField("category_name_sinhala")
	case "category_tamil_unique":
		return DuplicateField("category_name_tamil")
	case "brand_name_unique":
		return DuplicateField("brand_name")
	case "brand_sinhala_unique":
		return DuplicateField("brand_name_sinhala")
	case "brand_tamil_unique":
		return DuplicateField("brand_name_tamil")
	case "product_sku_unique":
		return DuplicateField("sku")
	case "product_barcode_unique":
		return DuplicateField("barcode")
	case "products_category_id_fkey":
		return database.InvalidField("category_id")
	case "products_brand_id_fkey":
		return database.InvalidField("brand_id")
	case "product_unit_locked":
		return ErrUnitLocked
	}
	return err
}

func (c Catalogue) read(ctx context.Context) (*sql.Tx, settings.Visibility, error) {
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, nil, err
	}
	visibility, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		tx.Rollback()
		return nil, nil, err
	}
	return tx, visibility, nil
}

func (c Catalogue) write(ctx context.Context) (*sql.Tx, settings.Visibility, error) {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	if err = settings.LockConfiguration(ctx, tx, false); err == nil {
		// Serialize classification replacement with ordinary product and directory edits.
		_, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(41304, 1)")
	}
	if err != nil {
		tx.Rollback()
		return nil, nil, err
	}
	visibility, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		tx.Rollback()
		return nil, nil, err
	}
	return tx, visibility, nil
}

func labelsOf(en, si, ta *string) *Labels {
	return &Labels{en, si, ta}
}

type Labels struct {
	English *string `json:"en,omitempty"`
	Sinhala *string `json:"si,omitempty"`
	Tamil   *string `json:"ta,omitempty"`
}

type Product struct {
	ID            string    `json:"id"`
	Revision      string    `json:"revision"`
	SKU           *string   `json:"sku,omitempty"`
	Barcode       *string   `json:"barcode,omitempty"`
	English       *string   `json:"product_name_english,omitempty"`
	Sinhala       *string   `json:"product_name_sinhala,omitempty"`
	Tamil         *string   `json:"product_name_tamil,omitempty"`
	CategoryID    *string   `json:"category_id,omitempty"`
	BrandID       *string   `json:"brand_id,omitempty"`
	SupplierID    *string   `json:"supplier_id,omitempty"`
	Unit          *string   `json:"unit_of_measure,omitempty"`
	List          *string   `json:"unit_selling_price,omitempty"`
	Offer         *string   `json:"offer_rate,omitempty"`
	Minimum       *string   `json:"minimum_stock_quantity,omitempty"`
	DescriptionEN *string   `json:"description_english,omitempty"`
	DescriptionSI *string   `json:"description_sinhala,omitempty"`
	DescriptionTA *string   `json:"description_tamil,omitempty"`
	ImageURL      *string   `json:"image_url,omitempty"`
	Status        *string   `json:"product_status,omitempty"`
	Updated       time.Time `json:"updated_at"`
	Name          *Labels   `json:"product_name,omitempty"`
	Category      *Labels   `json:"category_labels,omitempty"`
	Brand         *string   `json:"brand_name,omitempty"`
	BrandLabels   *Labels   `json:"brand_labels,omitempty"`
	Billing       *string   `json:"unit_billing_price,omitempty"`
	Available     *string   `json:"available_stock,omitempty"`
	StockStatus   *string   `json:"stock_status,omitempty"`
	NearestExpiry *string   `json:"nearest_expiry_date"`
	UnitLocked    bool      `json:"unit_locked"`
}

func (p *Product) values() map[string]**string {
	return map[string]**string{
		"sku": &p.SKU, "barcode": &p.Barcode, "product_name_english": &p.English,
		"product_name_sinhala": &p.Sinhala, "product_name_tamil": &p.Tamil,
		"category_id": &p.CategoryID, "brand_id": &p.BrandID, "supplier_id": &p.SupplierID,
		"unit_of_measure": &p.Unit, "unit_selling_price": &p.List, "offer_rate": &p.Offer,
		"minimum_stock_quantity": &p.Minimum, "description_english": &p.DescriptionEN,
		"description_sinhala": &p.DescriptionSI, "description_tamil": &p.DescriptionTA,
		"product_image": &p.ImageURL, "product_status": &p.Status,
	}
}

func productVisibility(key string) string {
	switch key {
	case "category_id":
		return "category"
	case "brand_id":
		return "brand"
	case "supplier_id":
		return "preferred_supplier"
	default:
		return key
	}
}

func (p Product) visible(v settings.Visibility) (Product, error) {
	price, err := BillingPrice(*p.List, *p.Offer)
	if err != nil {
		return Product{}, err
	}
	if v.Enabled("unit_billing_price") {
		p.Billing = &price
	}
	if v.Enabled("product_name") {
		p.Name = labelsOf(p.English, p.Sinhala, p.Tamil)
	}
	if !v.Enabled("available_stock") {
		p.Available = nil
	}
	if !v.Enabled("stock_status") {
		p.StockStatus = nil
	}
	if !v.Enabled("nearest_expiry_date") {
		p.NearestExpiry = nil
	}
	if !v.Enabled("category") {
		p.Category = nil
	} else if p.Category != nil {
		if !v.Enabled("category_name_english") {
			p.Category.English = nil
		}
		if !v.Enabled("category_name_sinhala") {
			p.Category.Sinhala = nil
		}
		if !v.Enabled("category_name_tamil") {
			p.Category.Tamil = nil
		}
	}
	if !v.Enabled("brand") || !v.Enabled("brand_name") {
		p.Brand = nil
		p.BrandLabels = nil
	}
	for key, target := range p.values() {
		if !v.Enabled(productVisibility(key)) {
			*target = nil
		}
	}
	if p.ImageURL != nil {
		p.ImageURL = new("/api/v1/products/" + p.ID + "/image?v=" + *p.ImageURL)
	}
	return p, nil
}

const productData = `sku, barcode, product_name_english, product_name_sinhala, product_name_tamil,
	category_id, brand_id, supplier_id, unit_of_measure, unit_selling_price, offer_rate, minimum_stock_quantity,
	description_english, description_sinhala, description_tamil, image_url, product_status, updated_at`
const productSelect = `p.product_id, p.sku, p.barcode, p.product_name_english, p.product_name_sinhala,
	p.product_name_tamil, p.category_id, p.brand_id, p.supplier_id, p.unit_of_measure, p.unit_selling_price::text,
	p.offer_rate::text, p.minimum_stock_quantity::text, p.description_english, p.description_sinhala,
	p.description_tamil, p.image_url, p.product_status, p.updated_at`
const productJoins = ` FROM products p LEFT JOIN categories c ON c.category_id = p.category_id
	LEFT JOIN brands b ON b.brand_id = p.brand_id`
const productLabels = `, c.category_name_english, c.category_name_sinhala, c.category_name_tamil,
	b.brand_name, b.brand_name_sinhala, b.brand_name_tamil`
const stockJoin = ` LEFT JOIN stock_availability a ON a.product_id = p.product_id`
const stockStatus = `CASE WHEN p.product_status = 'inactive' THEN 'inactive'
	WHEN a.quantity IS NULL THEN 'out' WHEN a.quantity <= p.minimum_stock_quantity THEN 'low' ELSE 'in_stock' END`
const stockColumns = `coalesce(a.quantity, 0.000000)::text, ` + stockStatus + `, to_char(a.nearest_expiry, 'YYYY-MM-DD')`

type productStock struct {
	available, status, expiry *string
}

func (stock *productStock) scanTargets() []any {
	return []any{&stock.available, &stock.status, &stock.expiry}
}

func (stock productStock) apply(p *Product) {
	p.Available, p.StockStatus, p.NearestExpiry = stock.available, stock.status, stock.expiry
}

func scanProduct(row scanner, withLabels bool, extra ...any) (Product, error) {
	var p Product
	targets := []any{&p.ID, &p.SKU, &p.Barcode, &p.English, &p.Sinhala, &p.Tamil, &p.CategoryID,
		&p.BrandID, &p.SupplierID, &p.Unit, &p.List, &p.Offer, &p.Minimum, &p.DescriptionEN,
		&p.DescriptionSI, &p.DescriptionTA, &p.ImageURL, &p.Status, &p.Updated}
	var labels Labels
	var brand Labels
	if withLabels {
		targets = append(targets, &labels.English, &labels.Sinhala, &labels.Tamil, &brand.English, &brand.Sinhala, &brand.Tamil)
	}
	if err := row.Scan(append(targets, extra...)...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return p, database.ErrNotFound
		}
		return p, err
	}
	var err error
	p.Revision, err = database.Revision(p)
	if brand.English != nil {
		p.Brand = brand.English
		p.BrandLabels = &brand
	}
	if p.CategoryID != nil && withLabels {
		p.Category = &labels
	}
	return p, err
}

func (c Catalogue) Product(ctx context.Context, id string) (Product, error) {
	tx, v, err := c.read(ctx)
	if err != nil {
		return Product{}, err
	}
	defer tx.Rollback()
	var locked bool
	var stock productStock
	p, err := scanProduct(tx.QueryRowContext(ctx, "SELECT "+productSelect+productLabels+
		", "+stockColumns+", catalogue_unit_locked(p.product_id)"+productJoins+stockJoin+" WHERE p.product_id = $1", id),
		true, append(stock.scanTargets(), &locked)...)
	if err != nil {
		return Product{}, err
	}
	stock.apply(&p)
	p.UnitLocked = locked
	out, err := p.visible(v)
	if err != nil {
		return Product{}, err
	}
	return out, tx.Commit()
}

type ProductFilter struct {
	Query, Status, StockStatus, Category, Brand, Cursor string
	Limit                                               int
}

type ProductPage struct {
	Items []Product `json:"items"`
	Total int       `json:"total"`
	Next  *string   `json:"next_cursor"`
}

func (c Catalogue) Products(ctx context.Context, f ProductFilter) (ProductPage, error) {
	tx, v, err := c.read(ctx)
	if err != nil {
		return ProductPage{}, err
	}
	defer tx.Rollback()
	if !v.Enabled("product_status") {
		f.Status = ""
	}
	if !v.Enabled("stock_status") {
		f.StockStatus = ""
	}
	if !v.Enabled("category") || !categoryNamesVisible(v) {
		f.Category = ""
	}
	if !v.Enabled("brand") || !v.Enabled("brand_name") {
		f.Brand = ""
	}
	q := strings.TrimSpace(f.Query)
	sku, barcode, names := v.Enabled("sku"), v.Enabled("barcode"), v.Enabled("product_name")
	if !sku && !barcode && !names {
		q = ""
	}
	const exact = `CASE WHEN $1 <> '' AND (($2 AND p.sku = $1) OR ($3 AND p.barcode = $1)) THEN '0' ELSE '1' END`
	const where = ` WHERE ($1 = '' OR ($2 AND p.sku = $1) OR ($3 AND p.barcode = $1) OR ($4 AND
		(strpos(lower(p.product_name_english), lower($1)) > 0 OR
		 strpos(lower(p.product_name_sinhala), lower($1)) > 0 OR
		 strpos(lower(p.product_name_tamil), lower($1)) > 0)))
		AND ($5 = '' OR p.product_status = $5)
		AND (nullif($7, '')::uuid IS NULL OR p.category_id = nullif($7, '')::uuid)
		AND (nullif($8, '')::uuid IS NULL OR p.brand_id = nullif($8, '')::uuid)`
	args := []any{q, sku, barcode, names, f.Status, f.StockStatus, f.Category, f.Brand}
	selection := " FROM products p" + where + " AND $6::text = ''"
	if f.StockStatus != "" {
		selection = " FROM products p" + stockJoin + where + " AND (" + stockStatus + ") = $6"
	}
	out := ProductPage{Items: []Product{}}
	var countErr error
	if q == "" && f.Status == "" && f.StockStatus == "" && f.Category == "" && f.Brand == "" {
		out.Total, countErr = ProductCount(ctx, tx)
	} else {
		countErr = tx.QueryRowContext(ctx, "SELECT count(*)"+selection, args...).Scan(&out.Total)
	}
	if countErr != nil {
		return out, countErr
	}
	rank, cursor, _ := strings.Cut(f.Cursor, ":")
	// Limit the selection before reading stock and display labels for each page row.
	rows, err := tx.QueryContext(ctx, "WITH page AS (SELECT p.product_id, "+exact+" AS match_rank"+selection+
		" AND (nullif($10, '')::uuid IS NULL OR ("+exact+", p.product_id) > ($9, nullif($10, '')::uuid))"+
		" ORDER BY match_rank, p.product_id LIMIT $11) SELECT "+productSelect+productLabels+", "+stockColumns+", page.match_rank"+
		productJoins+` JOIN page USING (product_id) LEFT JOIN LATERAL (
			SELECT quantity, nearest_expiry FROM stock_availability WHERE product_id = p.product_id LIMIT 1
		) a ON true ORDER BY page.match_rank,p.product_id`, append(args, rank, cursor, f.Limit+1)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var last string
	for rows.Next() {
		var stock productStock
		p, err := scanProduct(rows, true, append(stock.scanTargets(), &rank)...)
		if err != nil {
			return out, err
		}
		if len(out.Items) == f.Limit {
			out.Next = &last
			break
		}
		last = rank + ":" + p.ID
		stock.apply(&p)
		item, err := p.visible(v)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	if err := rows.Close(); err != nil {
		return out, err
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func ProductCount(ctx context.Context, tx *sql.Tx) (int, error) {
	var count int
	err := tx.QueryRowContext(ctx, "SELECT count(*) FROM products").Scan(&count)
	return count, err
}

func cleanText(key, value string, limit int, multiline bool) (*string, error) {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\r\n", "\n"))
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > limit ||
		strings.ContainsFunc(value, func(r rune) bool {
			return unicode.IsControl(r) && !(multiline && (r == '\n' || r == '\t'))
		}) {
		return nil, database.InvalidField(key)
	}
	if value == "" {
		return nil, nil
	}
	return &value, nil
}

func translateProductField(key, value string) (*string, error) {
	if key == "product_status" && value != "active" && value != "inactive" {
		return nil, database.InvalidField(key)
	}
	if strings.HasPrefix(key, "description_") {
		return cleanText(key, value, 2000, true)
	}
	return cleanText(key, value, 120, false)
}

func (c Catalogue) SaveProduct(ctx context.Context, actor, requestID, id, revision string, changes map[string]string) (Product, error) {
	tx, v, err := c.write(ctx)
	if err != nil {
		return Product{}, err
	}
	defer tx.Rollback()
	p := Product{Offer: new("0"), Minimum: new("0"), Status: new("inactive")}
	if id != "" {
		p, err = scanProduct(tx.QueryRowContext(ctx, "SELECT "+productSelect+" FROM products p WHERE p.product_id = $1 FOR UPDATE", id), false)
		if err != nil {
			return Product{}, err
		}
		if p.Revision != revision {
			return Product{}, database.ErrStale
		}
	}
	previousSupplier := p.SupplierID
	targets := p.values()
	fields := make([]string, 0, len(changes))
	for key, value := range changes {
		if !v.Enabled(productVisibility(key)) {
			return Product{}, database.HiddenField(key)
		}
		target, ok := targets[key]
		if !ok {
			return Product{}, database.InvalidField(key)
		}
		fields = append(fields, key)
		if key == "product_image" {
			continue
		}
		*target, err = translateProductField(key, value)
		if err != nil {
			return Product{}, err
		}
	}
	slices.Sort(fields)
	for _, key := range []string{"sku", "unit_of_measure", "unit_selling_price", "offer_rate", "minimum_stock_quantity", "product_status"} {
		if *targets[key] == nil {
			return Product{}, database.InvalidField(key)
		}
	}
	if p.English == nil && p.Sinhala == nil && p.Tamil == nil {
		return Product{}, database.InvalidField("product_name")
	}
	if _, err := BillingPrice(*p.List, *p.Offer); err != nil {
		return Product{}, err
	}
	if err := ValidateQuantity(*p.Unit, *p.Minimum, "minimum_stock_quantity", true); err != nil {
		return Product{}, err
	}
	if p.SupplierID != nil && (previousSupplier == nil || *p.SupplierID != *previousSupplier) {
		if err := LockActiveSupplier(ctx, tx, *p.SupplierID); err != nil {
			return Product{}, err
		}
	}
	if image, supplied := changes["product_image"]; supplied {
		p.ImageURL, err = c.images.save(image)
		if err != nil {
			return Product{}, err
		}
	}
	args := []any{p.SKU, p.Barcode, p.English, p.Sinhala, p.Tamil, p.CategoryID, p.BrandID, p.SupplierID, p.Unit,
		p.List, p.Offer, p.Minimum, p.DescriptionEN, p.DescriptionSI, p.DescriptionTA, p.ImageURL, p.Status}
	query, action := "INSERT INTO products AS p ("+productData+") VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,clock_timestamp())", "product_created"
	if id != "" {
		query, action = "UPDATE products AS p SET ("+productData+") = ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,clock_timestamp()) WHERE product_id = $18", "product_updated"
		args = append(args, id)
	}
	if err := tx.QueryRowContext(ctx, query+" RETURNING product_id", args...).Scan(&id); err != nil {
		return Product{}, catalogueWriteError(err)
	}
	if err := database.Audit(ctx, tx, requestID, action, &actor, "product", &id, fields...); err != nil {
		return Product{}, err
	}
	var stock productStock
	var locked bool
	saved, err := scanProduct(tx.QueryRowContext(ctx, "SELECT "+productSelect+productLabels+
		", "+stockColumns+", catalogue_unit_locked(p.product_id)"+productJoins+stockJoin+" WHERE p.product_id = $1", id),
		true, append(stock.scanTargets(), &locked)...)
	if err != nil {
		return Product{}, err
	}
	stock.apply(&saved)
	saved.UnitLocked = locked
	out, err := saved.visible(v)
	if err != nil {
		return Product{}, err
	}
	return out, tx.Commit()
}

func (c Catalogue) ProductImage(ctx context.Context, id string) (*os.File, error) {
	tx, v, err := c.read(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if !v.Enabled("product_image") {
		return nil, database.ErrNotFound
	}
	var name string
	err = tx.QueryRowContext(ctx, "SELECT image_url FROM products WHERE product_id = $1 AND image_url IS NOT NULL", id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, database.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return c.images.open(name)
}

func (c Catalogue) PreviewPrice(ctx context.Context, id string, values map[string]string) (string, error) {
	tx, v, err := c.read(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if !v.Enabled("unit_billing_price") {
		return "", database.HiddenField("unit_billing_price")
	}
	list, offer := "", "0"
	if id != "" {
		err := tx.QueryRowContext(ctx, "SELECT unit_selling_price::text, offer_rate::text FROM products WHERE product_id = $1", id).Scan(&list, &offer)
		if errors.Is(err, sql.ErrNoRows) {
			return "", database.ErrNotFound
		}
		if err != nil {
			return "", err
		}
	}
	for key, target := range map[string]*string{"unit_selling_price": &list, "offer_rate": &offer} {
		if value, present := values[key]; present {
			if !v.Enabled(key) {
				return "", database.HiddenField(key)
			}
			*target = value
		}
	}
	result, err := BillingPrice(list, offer)
	if err != nil {
		return "", err
	}
	return result, tx.Commit()
}
