-- +goose Up
CREATE TABLE stock_locations (
    storage_location_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    storage_location_name text NOT NULL CHECK (length(catalogue_normalized_label(storage_location_name)) BETWEEN 1 AND 120),
    location_status text NOT NULL DEFAULT 'active' CHECK (location_status IN ('active', 'inactive')),
    CHECK (storage_location_id <> '00000000-0000-4000-8000-000000000001' OR location_status = 'active')
);
CREATE UNIQUE INDEX stock_location_name_unique ON stock_locations (catalogue_normalized_label(storage_location_name));
INSERT INTO stock_locations (storage_location_id, storage_location_name)
VALUES ('00000000-0000-4000-8000-000000000001', 'Main Store');

CREATE TABLE stock_receipts (
    stock_receipt_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    supplier_id uuid REFERENCES suppliers ON DELETE RESTRICT,
    supplier_invoice_number text CHECK (length(btrim(supplier_invoice_number)) BETWEEN 1 AND 120),
    supplier_billing_date date CHECK (isfinite(supplier_billing_date)),
    received_at timestamptz NOT NULL CHECK (isfinite(received_at))
);
CREATE UNIQUE INDEX stock_receipt_supplier_invoice_unique ON stock_receipts (supplier_id, supplier_invoice_number)
    WHERE supplier_invoice_number IS NOT NULL;

CREATE TABLE stock_batches (
    batch_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    stock_receipt_id uuid NOT NULL REFERENCES stock_receipts ON DELETE RESTRICT,
    product_id uuid NOT NULL REFERENCES products ON DELETE RESTRICT,
    batch_number text CHECK (length(btrim(batch_number)) BETWEEN 1 AND 120),
    expiry_date date CHECK (isfinite(expiry_date)),
    received_quantity numeric(18,6) NOT NULL CHECK (received_quantity > 0 AND received_quantity <> 'NaN'),
    unit_purchase_cost numeric(18,6) NOT NULL CHECK (unit_purchase_cost >= 0 AND unit_purchase_cost <> 'NaN'),
    UNIQUE (batch_id, product_id)
);
CREATE INDEX stock_batch_receipt_idx ON stock_batches (stock_receipt_id, batch_id);
CREATE INDEX stock_batch_product_expiry_idx ON stock_batches (product_id, expiry_date, stock_receipt_id);
CREATE INDEX stock_batch_number_idx ON stock_batches (batch_number) WHERE batch_number IS NOT NULL;

CREATE TABLE stock_balances (
    stock_balance_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    product_id uuid NOT NULL REFERENCES products ON DELETE RESTRICT,
    batch_id uuid NOT NULL,
    storage_location_id uuid NOT NULL REFERENCES stock_locations ON DELETE RESTRICT,
    stock_condition text NOT NULL CHECK (stock_condition IN ('saleable', 'held', 'damaged')),
    on_hand_quantity numeric(18,6) NOT NULL CHECK (on_hand_quantity >= 0 AND on_hand_quantity <> 'NaN'),
    updated_at timestamptz NOT NULL CHECK (isfinite(updated_at)),
    FOREIGN KEY (batch_id, product_id) REFERENCES stock_batches (batch_id, product_id) ON DELETE RESTRICT,
    UNIQUE (product_id, batch_id, storage_location_id, stock_condition)
);
CREATE INDEX stock_balance_product_condition_idx ON stock_balances (product_id, stock_condition);
CREATE INDEX occupied_stock_location_idx ON stock_balances (storage_location_id) WHERE on_hand_quantity > 0;

CREATE TABLE stock_movements (
    movement_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    movement_date_and_time timestamptz NOT NULL CHECK (isfinite(movement_date_and_time)),
    movement_type text NOT NULL CHECK (movement_type IN ('opening', 'receipt', 'sale', 'return', 'adjustment', 'loss')),
    product_id uuid NOT NULL REFERENCES products ON DELETE RESTRICT,
    batch_id uuid NOT NULL,
    storage_location_id uuid NOT NULL REFERENCES stock_locations ON DELETE RESTRICT,
    stock_condition text NOT NULL CHECK (stock_condition IN ('saleable', 'held', 'damaged')),
    quantity_before numeric(18,6) NOT NULL CHECK (quantity_before >= 0 AND quantity_before <> 'NaN'),
    quantity_change numeric(18,6) NOT NULL CHECK (quantity_change <> 0 AND quantity_change <> 'NaN'),
    quantity_after numeric(18,6) NOT NULL CHECK (quantity_after >= 0 AND quantity_after <> 'NaN'),
    unit_cost numeric(18,6) NOT NULL CHECK (unit_cost >= 0 AND unit_cost <> 'NaN'),
    reference_number text NOT NULL CHECK (length(btrim(reference_number)) > 0),
    reason text CHECK (length(btrim(reason)) > 0),
    notes text,
    admin_id uuid NOT NULL REFERENCES admin_accounts ON DELETE RESTRICT,
    FOREIGN KEY (batch_id, product_id) REFERENCES stock_batches (batch_id, product_id) ON DELETE RESTRICT,
    CHECK (quantity_before + quantity_change = quantity_after),
    CHECK (movement_type NOT IN ('opening', 'adjustment', 'loss') OR reason IS NOT NULL)
);
CREATE INDEX stock_movement_product_time_idx ON stock_movements (product_id, movement_date_and_time, movement_id);
CREATE INDEX stock_movement_type_time_idx ON stock_movements (movement_type, movement_date_and_time, movement_id);
CREATE INDEX stock_movement_reference_idx ON stock_movements (reference_number);
CREATE UNIQUE INDEX stock_movement_inbound_batch_unique ON stock_movements (batch_id)
    WHERE movement_type IN ('opening', 'receipt');

-- +goose StatementBegin
CREATE FUNCTION prevent_occupied_location_deactivation() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.location_status = 'inactive' AND OLD.location_status <> NEW.location_status AND EXISTS (
        SELECT FROM stock_balances
        WHERE storage_location_id = OLD.storage_location_id AND on_hand_quantity > 0
    ) THEN
        RAISE EXCEPTION 'stock location is occupied' USING ERRCODE = '23514', CONSTRAINT = 'stock_location_occupied';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER stock_location_deactivation BEFORE UPDATE OF location_status ON stock_locations
    FOR EACH ROW EXECUTE FUNCTION prevent_occupied_location_deactivation();

-- +goose StatementBegin
CREATE FUNCTION protect_default_stock_location() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'default stock location must remain active' USING ERRCODE = '23514',
        CONSTRAINT = 'default_stock_location_required';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER stock_location_permanent_delete BEFORE DELETE ON stock_locations
    FOR EACH ROW WHEN (OLD.storage_location_id = '00000000-0000-4000-8000-000000000001')
    EXECUTE FUNCTION protect_default_stock_location();
CREATE TRIGGER stock_location_permanent_id BEFORE UPDATE OF storage_location_id ON stock_locations
    FOR EACH ROW WHEN (OLD.storage_location_id = '00000000-0000-4000-8000-000000000001'
        AND NEW.storage_location_id <> OLD.storage_location_id)
    EXECUTE FUNCTION protect_default_stock_location();

-- +goose StatementBegin
CREATE FUNCTION require_active_balance_location() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE status text;
BEGIN
    IF NEW.on_hand_quantity > 0 THEN
        SELECT location_status INTO status FROM stock_locations
            WHERE storage_location_id = NEW.storage_location_id FOR SHARE;
        IF status IS DISTINCT FROM 'active' THEN
            RAISE EXCEPTION 'stock location is inactive' USING ERRCODE = '23514', CONSTRAINT = 'stock_location_inactive';
        END IF;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER stock_balance_location BEFORE INSERT OR UPDATE ON stock_balances
    FOR EACH ROW EXECUTE FUNCTION require_active_balance_location();

GRANT SELECT, INSERT ON stock_locations TO superpos_app;
GRANT UPDATE (storage_location_name, location_status) ON stock_locations TO superpos_app;
GRANT SELECT ON stock_receipts, stock_batches, stock_balances, stock_movements TO superpos_app;
