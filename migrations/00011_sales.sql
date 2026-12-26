-- +goose Up
CREATE TABLE customers (
    customer_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_name text,
    mobile_number text,
    membership_number text CHECK (membership_number = btrim(membership_number) AND membership_number <> '')
);
CREATE UNIQUE INDEX customer_membership_unique ON customers (membership_number) WHERE membership_number IS NOT NULL;

CREATE SEQUENCE sale_invoice_number_seq MAXVALUE 18014398509480;
CREATE TABLE sales (
    transaction_id uuid PRIMARY KEY,
    invoice_number text NOT NULL UNIQUE CHECK (btrim(invoice_number) <> ''),
    transaction_date_and_time timestamptz NOT NULL CHECK (isfinite(transaction_date_and_time)),
    customer_id uuid REFERENCES customers ON DELETE RESTRICT,
    sale_status text NOT NULL CHECK (sale_status IN ('pending', 'posted', 'cancelled')),
    payment_status text NOT NULL CHECK (payment_status IN ('unpaid', 'partial', 'paid')),
    subtotal numeric(18,2) NOT NULL CHECK (subtotal >= 0 AND subtotal <> 'NaN'),
    item_discount_total numeric(18,2) NOT NULL CHECK (item_discount_total >= 0),
    invoice_discount numeric(18,2) NOT NULL CHECK (invoice_discount >= 0),
    loyalty_discount numeric(18,2) NOT NULL CHECK (loyalty_discount >= 0),
    total_discount numeric(18,2) NOT NULL CHECK (total_discount = item_discount_total + invoice_discount + loyalty_discount AND total_discount <= subtotal),
    taxable_amount numeric(18,2) NOT NULL CHECK (taxable_amount BETWEEN 0 AND subtotal - total_discount),
    tax_amount numeric(18,2) NOT NULL CHECK (tax_amount >= 0 AND tax_amount <> 'NaN'),
    additional_charges numeric(18,2) NOT NULL CHECK (additional_charges >= 0 AND additional_charges <> 'NaN'),
    grand_total numeric(18,2) NOT NULL CHECK (grand_total = subtotal - total_discount + tax_amount + additional_charges),
    loyalty_points_earned integer NOT NULL DEFAULT 0 CHECK (loyalty_points_earned >= 0),
    loyalty_points_redeemed integer NOT NULL DEFAULT 0 CHECK (loyalty_points_redeemed >= 0),
    notes text,
    CHECK (sale_status <> 'cancelled' OR payment_status = 'unpaid')
);
CREATE INDEX sale_trade_idx ON sales (transaction_date_and_time DESC, transaction_id DESC);
CREATE INDEX sale_customer_idx ON sales (customer_id, transaction_date_and_time DESC) WHERE customer_id IS NOT NULL;
CREATE INDEX sale_payment_status_idx ON sales (payment_status, transaction_date_and_time DESC);

CREATE TABLE sale_items (
    sale_item_id uuid PRIMARY KEY,
    transaction_id uuid NOT NULL REFERENCES sales ON DELETE RESTRICT,
    product_id uuid NOT NULL REFERENCES products ON DELETE RESTRICT,
    batch_id uuid NOT NULL,
    sku text NOT NULL CHECK (btrim(sku) <> ''),
    barcode text,
    product_name text NOT NULL CHECK (btrim(product_name) <> ''),
    unit_of_measure text NOT NULL CHECK (unit_of_measure IN ('piece', 'kg', 'litre')),
    quantity numeric(18,6) NOT NULL CHECK (quantity > 0 AND quantity <> 'NaN' AND (unit_of_measure <> 'piece' OR quantity = trunc(quantity))),
    unit_selling_price numeric(18,2) NOT NULL CHECK (unit_selling_price >= 0 AND unit_selling_price <> 'NaN'),
    unit_billing_price numeric(18,2) NOT NULL CHECK (unit_billing_price BETWEEN 0 AND unit_selling_price),
    unit_cost_at_sale numeric(18,6) NOT NULL CHECK (unit_cost_at_sale >= 0 AND unit_cost_at_sale <> 'NaN'),
    discount_amount numeric(18,2) NOT NULL CHECK (discount_amount >= 0 AND discount_amount <> 'NaN'),
    tax_amount numeric(18,2) NOT NULL CHECK (tax_amount >= 0 AND tax_amount <> 'NaN'),
    line_total numeric(18,2) NOT NULL CHECK (line_total >= tax_amount AND line_total <> 'NaN'),
    FOREIGN KEY (batch_id, product_id) REFERENCES stock_batches (batch_id, product_id) ON DELETE RESTRICT
);
CREATE INDEX sale_items_transaction_idx ON sale_items (transaction_id);
CREATE INDEX sale_items_product_idx ON sale_items (product_id, transaction_id);
CREATE INDEX sale_items_barcode_idx ON sale_items (barcode) WHERE barcode IS NOT NULL;

CREATE TABLE sale_payments (
    payment_id uuid PRIMARY KEY,
    transaction_id uuid NOT NULL REFERENCES sales ON DELETE RESTRICT,
    payment_date_and_time timestamptz NOT NULL CHECK (isfinite(payment_date_and_time)),
    payment_method text NOT NULL CHECK (payment_method IN ('cash', 'card', 'qr', 'bank_transfer')),
    payment_reference text,
    payment_amount numeric(18,2) NOT NULL CHECK (payment_amount > 0 AND payment_amount <> 'NaN'),
    payment_status text NOT NULL CHECK (payment_status IN ('pending', 'confirmed', 'failed', 'reversed')),
    CHECK ((payment_method = 'cash' AND payment_reference IS NULL AND payment_status = 'confirmed') OR
           (payment_method <> 'cash' AND payment_reference IS NOT NULL AND length(payment_reference) <= 120 AND
            payment_reference ~ '^[a-z0-9][a-z0-9_-]{0,31}:[A-Za-z0-9][A-Za-z0-9._-]*$'))
);
CREATE UNIQUE INDEX sale_payment_reference_unique ON sale_payments (payment_method, payment_reference) WHERE payment_reference IS NOT NULL;
CREATE INDEX sale_payments_transaction_idx ON sale_payments (transaction_id, payment_status);
CREATE INDEX sale_payments_method_idx ON sale_payments (payment_method, payment_date_and_time);

-- +goose StatementBegin
CREATE FUNCTION check_posted_sale_totals() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    current_sale sales%ROWTYPE;
    line_count bigint;
    line_value numeric;
    line_discount numeric;
    line_tax numeric;
    confirmed numeric;
    pending numeric;
    payment_state text;
BEGIN
    SELECT * INTO STRICT current_sale FROM sales WHERE transaction_id = NEW.transaction_id;
    IF current_sale.sale_status <> 'posted' THEN
        RETURN NULL;
    END IF;
    SELECT count(*), sum(line_total), sum(discount_amount), sum(tax_amount)
        INTO line_count, line_value, line_discount, line_tax
        FROM sale_items WHERE transaction_id = current_sale.transaction_id;
    SELECT coalesce(sum(payment_amount) FILTER (WHERE payment_status = 'confirmed'), 0),
           coalesce(sum(payment_amount) FILTER (WHERE payment_status = 'pending'), 0)
        INTO confirmed, pending FROM sale_payments WHERE transaction_id = current_sale.transaction_id;
    payment_state := CASE WHEN confirmed = current_sale.grand_total THEN 'paid'
        WHEN confirmed = 0 THEN 'unpaid' ELSE 'partial' END;
    IF line_count = 0 OR line_value + current_sale.additional_charges <> current_sale.grand_total
        OR line_discount <> current_sale.total_discount OR line_tax <> current_sale.tax_amount
        OR confirmed + pending > current_sale.grand_total OR payment_state <> current_sale.payment_status THEN
        RAISE EXCEPTION 'posted sale totals do not reconcile' USING ERRCODE = '23514';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE CONSTRAINT TRIGGER reconcile_posted_sale AFTER INSERT OR UPDATE ON sales
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_posted_sale_totals();

ALTER TABLE command_receipts ADD COLUMN result_payload jsonb;
ALTER TABLE command_receipts ADD CHECK (operation NOT IN ('post_sale', 'collect_sale_payment') OR
    (completed_at IS NULL AND result_payload IS NULL) OR
    (completed_at IS NOT NULL AND result_payload IS NOT NULL AND jsonb_typeof(result_payload) = 'object'));

GRANT SELECT ON customers, sales, sale_items, sale_payments TO superpos_app;
GRANT INSERT ON sales, sale_items, sale_payments TO superpos_app;
GRANT UPDATE (payment_status) ON sales TO superpos_app;
GRANT UPDATE (payment_status, payment_date_and_time) ON sale_payments TO superpos_app;
GRANT USAGE ON SEQUENCE sale_invoice_number_seq TO superpos_app;
GRANT UPDATE (result_payload, result_id) ON command_receipts TO superpos_app;
