-- +goose Up
CREATE TABLE command_receipts (
    operation text NOT NULL CHECK (length(btrim(operation)) > 0),
    request_key uuid NOT NULL,
    actor_id uuid NOT NULL REFERENCES admin_accounts ON DELETE RESTRICT,
    request_digest text NOT NULL CHECK (request_digest ~ '^[0-9a-f]{64}$'),
    result_id uuid NOT NULL DEFAULT gen_random_uuid(),
    completed_at timestamptz CHECK (isfinite(completed_at)),
    PRIMARY KEY (operation, request_key)
);

CREATE VIEW stock_availability AS
SELECT b.product_id, sum(b.on_hand_quantity) AS quantity, min(lot.expiry_date) AS nearest_expiry
FROM stock_balances b
JOIN stock_batches lot USING (batch_id, product_id)
JOIN products p USING (product_id)
WHERE p.product_status = 'active' AND b.stock_condition = 'saleable' AND b.on_hand_quantity > 0
    AND (lot.expiry_date IS NULL OR lot.expiry_date > (transaction_timestamp() AT TIME ZONE 'Asia/Colombo')::date)
GROUP BY b.product_id;

GRANT SELECT, INSERT ON command_receipts TO superpos_app;
GRANT UPDATE (completed_at) ON command_receipts TO superpos_app;
GRANT INSERT ON stock_receipts, stock_batches, stock_balances, stock_movements TO superpos_app;
GRANT SELECT ON stock_availability TO superpos_app;
