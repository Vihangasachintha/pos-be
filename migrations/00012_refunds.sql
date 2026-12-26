-- +goose Up
ALTER TABLE sale_payments ADD UNIQUE (payment_id, transaction_id, payment_method);

CREATE TABLE refunds (
    refund_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    transaction_id uuid NOT NULL REFERENCES sales ON DELETE RESTRICT,
    payment_id uuid NOT NULL,
    refund_group_id uuid NOT NULL,
    refund_date_and_time timestamptz NOT NULL CHECK (isfinite(refund_date_and_time)),
    refund_amount numeric(18,2) NOT NULL CHECK (refund_amount > 0 AND refund_amount <> 'NaN'),
    refund_method text NOT NULL,
    refund_reference text,
    refund_status text NOT NULL CHECK (refund_status IN ('pending','confirmed','failed')),
    refund_reason text NOT NULL CHECK (length(btrim(refund_reason)) BETWEEN 1 AND 500),
    UNIQUE (refund_id, transaction_id),
    FOREIGN KEY (payment_id, transaction_id, refund_method)
        REFERENCES sale_payments (payment_id, transaction_id, payment_method) ON DELETE RESTRICT,
    FOREIGN KEY (refund_group_id, transaction_id)
        REFERENCES refunds (refund_id, transaction_id) ON DELETE RESTRICT,
    CHECK ((refund_method = 'cash' AND refund_reference IS NULL AND refund_status = 'confirmed') OR
           (refund_method <> 'cash' AND length(refund_reference) <= 120 AND
            refund_reference IS NOT NULL AND refund_reference ~ '^[a-z0-9][a-z0-9_-]{0,31}:[A-Za-z0-9][A-Za-z0-9._-]*$'))
);
CREATE UNIQUE INDEX refund_reference_unique ON refunds (refund_method, refund_reference) WHERE refund_reference IS NOT NULL;
CREATE UNIQUE INDEX refund_active_group_payment ON refunds (refund_group_id, payment_id) WHERE refund_status <> 'failed';
CREATE INDEX refunds_transaction_group ON refunds (transaction_id, refund_group_id);
CREATE INDEX refunds_group ON refunds (refund_group_id, payment_id);
CREATE INDEX refunds_payment ON refunds (payment_id) WHERE refund_status <> 'failed';
CREATE INDEX refunds_settled_at ON refunds (refund_date_and_time, transaction_id) WHERE refund_status = 'confirmed';

CREATE TABLE refund_items (
    refund_item_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    refund_id uuid NOT NULL REFERENCES refunds ON DELETE RESTRICT,
    sale_item_id uuid NOT NULL REFERENCES sale_items ON DELETE RESTRICT,
    returned_quantity numeric(18,6) NOT NULL CHECK (returned_quantity >= 0 AND returned_quantity <> 'NaN'),
    refunded_line_amount numeric(18,2) NOT NULL CHECK (refunded_line_amount >= 0 AND refunded_line_amount <> 'NaN'),
    refunded_tax_amount numeric(18,2) NOT NULL CHECK (refunded_tax_amount BETWEEN 0 AND refunded_line_amount),
    restocked_quantity numeric(18,6) NOT NULL CHECK (restocked_quantity BETWEEN 0 AND returned_quantity),
    UNIQUE (refund_id, sale_item_id)
);
CREATE INDEX refund_items_sale_item ON refund_items (sale_item_id);

-- +goose StatementBegin
CREATE FUNCTION check_refund_item_source() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT FROM refunds r JOIN sale_items i USING (transaction_id)
        WHERE r.refund_id = NEW.refund_id AND i.sale_item_id = NEW.sale_item_id
          AND (NEW.returned_quantity = 0 OR r.refund_id = r.refund_group_id)
          AND (i.unit_of_measure <> 'piece' OR
               (NEW.returned_quantity = trunc(NEW.returned_quantity) AND
                NEW.restocked_quantity = trunc(NEW.restocked_quantity)))
          AND NEW.returned_quantity <= i.quantity AND NEW.refunded_line_amount <= i.line_total
          AND NEW.refunded_tax_amount <= i.tax_amount
    ) THEN
        RAISE EXCEPTION 'refund allocation must match its original line' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER refund_item_source BEFORE INSERT OR UPDATE ON refund_items
    FOR EACH ROW EXECUTE FUNCTION check_refund_item_source();

-- +goose StatementBegin
CREATE FUNCTION check_refund_totals() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    leg refunds%ROWTYPE;
BEGIN
    SELECT * INTO STRICT leg FROM refunds WHERE refund_id = NEW.refund_id;
    IF NOT EXISTS (SELECT FROM refunds anchor WHERE anchor.refund_id = leg.refund_group_id
                   AND anchor.refund_group_id = anchor.refund_id) OR
       leg.refund_amount <> (SELECT coalesce(sum(refunded_line_amount),0) FROM refund_items WHERE refund_id = leg.refund_id) OR
       NOT EXISTS (SELECT FROM sale_payments p WHERE p.payment_id = leg.payment_id AND p.payment_status = 'confirmed'
          AND p.payment_amount >= (SELECT coalesce(sum(r.refund_amount),0) FROM refunds r
                                   WHERE r.payment_id = p.payment_id AND r.refund_status <> 'failed')) THEN
        RAISE EXCEPTION 'refund amounts or payment do not reconcile' USING ERRCODE = '23514';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE CONSTRAINT TRIGGER reconcile_refund AFTER INSERT OR UPDATE ON refunds
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_refund_totals();
CREATE CONSTRAINT TRIGGER reconcile_refund_item AFTER INSERT OR UPDATE ON refund_items
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_refund_totals();

ALTER TABLE command_receipts ADD CHECK (operation NOT IN ('reserve_refund','settle_refund','replace_refund') OR
    (completed_at IS NULL AND result_payload IS NULL) OR
    (completed_at IS NOT NULL AND result_payload IS NOT NULL AND jsonb_typeof(result_payload) = 'object'));
CREATE INDEX refund_command_result ON command_receipts (result_id) WHERE operation = 'reserve_refund';

GRANT SELECT, INSERT ON refunds, refund_items TO superpos_app;
GRANT UPDATE (refund_status, refund_date_and_time) ON refunds TO superpos_app;
GRANT UPDATE (restocked_quantity) ON refund_items TO superpos_app;
