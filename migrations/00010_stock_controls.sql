-- +goose Up
GRANT UPDATE (on_hand_quantity, updated_at) ON stock_balances TO superpos_app;

CREATE INDEX stock_movement_time_idx ON stock_movements (movement_date_and_time DESC, movement_id DESC);
CREATE INDEX stock_movement_sale_return_ref_idx ON stock_movements (reference_number text_pattern_ops)
    WHERE movement_type IN ('sale', 'return', 'adjustment', 'loss');
CREATE INDEX stock_movement_return_origin_idx ON stock_movements ((split_part(reference_number, ':', 4)))
    WHERE movement_type = 'return';
CREATE INDEX stock_movement_offset_origin_idx ON stock_movements ((split_part(reference_number, ':', 4)))
    WHERE movement_type = 'adjustment' AND split_part(reference_number, ':', 3) = 'offset';

CREATE FUNCTION stock_is_available(product_status text, stock_condition text, quantity numeric, expiry date, trade_day date)
RETURNS boolean LANGUAGE sql IMMUTABLE PARALLEL SAFE
RETURN product_status = 'active' AND stock_condition = 'saleable' AND quantity > 0
    AND (expiry IS NULL OR expiry > trade_day);

CREATE OR REPLACE VIEW stock_availability AS
SELECT b.product_id, sum(b.on_hand_quantity) AS quantity, min(lot.expiry_date) AS nearest_expiry
FROM stock_balances b
JOIN stock_batches lot USING (batch_id, product_id)
JOIN products p USING (product_id)
WHERE stock_is_available(p.product_status, b.stock_condition, b.on_hand_quantity, lot.expiry_date,
    (transaction_timestamp() AT TIME ZONE 'Asia/Colombo')::date)
GROUP BY b.product_id;
