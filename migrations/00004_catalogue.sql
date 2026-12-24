-- +goose Up
CREATE TABLE categories (
    category_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    category_name_english text,
    category_name_sinhala text,
    category_name_tamil text,
    CHECK (num_nonnulls(category_name_english, category_name_sinhala, category_name_tamil) > 0),
    CHECK (length(btrim(category_name_english)) BETWEEN 1 AND 120),
    CHECK (length(btrim(category_name_sinhala)) BETWEEN 1 AND 120),
    CHECK (length(btrim(category_name_tamil)) BETWEEN 1 AND 120)
);

-- Use a single normalization for both directory names and their uniqueness checks.
-- +goose StatementBegin
CREATE FUNCTION catalogue_normalized_label(value text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
RETURN lower(btrim(regexp_replace(value, '[[:space:]]+', ' ', 'g')));
-- +goose StatementEnd

CREATE UNIQUE INDEX category_english_unique ON categories (catalogue_normalized_label(category_name_english));
CREATE UNIQUE INDEX category_sinhala_unique ON categories (catalogue_normalized_label(category_name_sinhala));
CREATE UNIQUE INDEX category_tamil_unique ON categories (catalogue_normalized_label(category_name_tamil));

CREATE TABLE brands (
    brand_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    brand_name text NOT NULL CHECK (length(btrim(brand_name)) BETWEEN 1 AND 120)
);
CREATE UNIQUE INDEX brand_name_unique ON brands (catalogue_normalized_label(brand_name));

CREATE TABLE products (
    product_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    sku text NOT NULL CONSTRAINT product_sku_unique UNIQUE CHECK (length(btrim(sku)) BETWEEN 1 AND 120),
    barcode text CONSTRAINT product_barcode_unique UNIQUE CHECK (length(btrim(barcode)) BETWEEN 1 AND 120),
    product_name_english text CHECK (length(btrim(product_name_english)) BETWEEN 1 AND 120),
    product_name_sinhala text CHECK (length(btrim(product_name_sinhala)) BETWEEN 1 AND 120),
    product_name_tamil text CHECK (length(btrim(product_name_tamil)) BETWEEN 1 AND 120),
    category_id uuid REFERENCES categories ON DELETE RESTRICT,
    brand_id uuid REFERENCES brands ON DELETE RESTRICT,
    supplier_id uuid REFERENCES suppliers ON DELETE RESTRICT,
    unit_of_measure text NOT NULL CHECK (unit_of_measure IN ('piece', 'kg', 'litre')),
    unit_selling_price numeric(18,2) NOT NULL CHECK (unit_selling_price >= 0 AND unit_selling_price <> 'NaN'),
    offer_rate numeric(7,4) NOT NULL DEFAULT 0 CHECK (offer_rate BETWEEN 0 AND 100),
    minimum_stock_quantity numeric(18,6) NOT NULL DEFAULT 0 CHECK (
        minimum_stock_quantity >= 0 AND minimum_stock_quantity <> 'NaN'
        AND (unit_of_measure <> 'piece' OR minimum_stock_quantity = trunc(minimum_stock_quantity))),
    description_english text CHECK (length(btrim(description_english)) BETWEEN 1 AND 2000),
    description_sinhala text CHECK (length(btrim(description_sinhala)) BETWEEN 1 AND 2000),
    description_tamil text CHECK (length(btrim(description_tamil)) BETWEEN 1 AND 2000),
    image_url text CHECK (image_url ~ '^[a-f0-9]{64}[.]png$'),
    product_status text NOT NULL DEFAULT 'inactive' CHECK (product_status IN ('active', 'inactive')),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (num_nonnulls(product_name_english, product_name_sinhala, product_name_tamil) > 0)
);
CREATE INDEX product_category_idx ON products (category_id);
CREATE INDEX product_brand_idx ON products (brand_id);
CREATE INDEX product_supplier_idx ON products (supplier_id);
CREATE INDEX product_status_idx ON products (product_status, product_id);

-- M04 has no movement records. Once the ledger exists, every movement writer must
-- lock the product row before validating the unit and writing the movement.
-- +goose StatementBegin
CREATE FUNCTION catalogue_unit_locked(id uuid) RETURNS boolean
LANGUAGE plpgsql VOLATILE AS $$
DECLARE
    ledger regclass := to_regclass('stock_movements');
    moved boolean;
BEGIN
    IF ledger IS NULL THEN
        RETURN false;
    END IF;
    EXECUTE format('SELECT EXISTS (SELECT FROM %s WHERE product_id = $1)', ledger) INTO moved USING id;
    RETURN moved;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION catalogue_freeze_unit() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.unit_of_measure <> NEW.unit_of_measure AND catalogue_unit_locked(OLD.product_id) THEN
        RAISE EXCEPTION 'product unit is locked' USING ERRCODE = '23514', CONSTRAINT = 'product_unit_locked';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER product_freeze_unit BEFORE UPDATE OF unit_of_measure ON products
    FOR EACH ROW EXECUTE FUNCTION catalogue_freeze_unit();

GRANT SELECT, INSERT, UPDATE ON products TO superpos_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON categories, brands TO superpos_app;

