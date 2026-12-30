\set ON_ERROR_STOP on
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL TIME ZONE 'Asia/Colombo';

-- The day selects flow totals. The snapshot supplies current balances and alerts.
WITH snapshot AS (
    SELECT :'trade_day'::date AS trade_day, transaction_timestamp() AS as_of
), day_sales AS (
    SELECT count(*) AS invoices, min(invoice_number) AS first_invoice_sort_key,
           max(invoice_number) AS last_invoice_sort_key,
           coalesce(sum(subtotal), 0) AS gross, coalesce(sum(total_discount), 0) AS discounts,
           coalesce(sum(grand_total), 0) AS invoiced
    FROM sales, snapshot
    WHERE sale_status = 'posted' AND transaction_date_and_time >= trade_day::timestamptz
      AND transaction_date_and_time < (trade_day + 1)::timestamptz AND transaction_date_and_time <= as_of
), day_payments AS (
    SELECT payment_method AS method, count(*) AS legs,
           count(payment_reference) AS referenced_legs, sum(payment_amount) AS amount
    FROM sale_payments JOIN sales USING (transaction_id) CROSS JOIN snapshot
    WHERE sale_status = 'posted' AND sale_payments.payment_status = 'confirmed'
      AND payment_date_and_time >= trade_day::timestamptz
      AND payment_date_and_time < (trade_day + 1)::timestamptz AND payment_date_and_time <= as_of
    GROUP BY payment_method
), day_refunds AS MATERIALIZED (
    SELECT refund_id, refund_amount, refund_method
    FROM refunds JOIN sales USING (transaction_id) CROSS JOIN snapshot
    WHERE sale_status = 'posted' AND refund_status = 'confirmed'
      AND refund_date_and_time >= trade_day::timestamptz
      AND refund_date_and_time < (trade_day + 1)::timestamptz AND refund_date_and_time <= as_of
), refunds_by_method AS (
    SELECT refund_method AS method, count(*) AS legs, sum(refund_amount) AS amount
    FROM day_refunds GROUP BY refund_method
), day_receipts AS (
    SELECT count(*) AS receipts, min(received_at) AS first_arrival, max(received_at) AS last_arrival
    FROM stock_receipts, snapshot
    WHERE received_at >= trade_day::timestamptz
      AND received_at < (trade_day + 1)::timestamptz AND received_at <= as_of
), ledger AS (
    SELECT product_id, batch_id, storage_location_id, stock_condition,
           sum(quantity_change) AS movement_quantity
    FROM stock_movements GROUP BY product_id, batch_id, storage_location_id, stock_condition
), stock AS (
    SELECT product_id, batch_id, storage_location_id, stock_condition, p.unit_of_measure,
           coalesce(b.on_hand_quantity, 0) AS physical,
           coalesce(l.movement_quantity, 0) AS movement_quantity,
           CASE WHEN stock_is_available(p.product_status, stock_condition, b.on_hand_quantity, lot.expiry_date,
                                       (snapshot.as_of AT TIME ZONE 'Asia/Colombo')::date)
                THEN b.on_hand_quantity ELSE 0 END AS available,
           coalesce(b.on_hand_quantity, 0) * lot.unit_purchase_cost AS carrying_cost
    FROM stock_balances b FULL JOIN ledger l USING (product_id, batch_id, storage_location_id, stock_condition)
    JOIN stock_batches lot USING (product_id, batch_id)
    JOIN products p USING (product_id)
    CROSS JOIN snapshot
), open_alerts AS (
    SELECT notification_type AS type, delivery_status AS delivery, count(*) AS events
    FROM notifications WHERE resolved_at IS NULL GROUP BY notification_type, delivery_status
), resolved_alerts AS (
    SELECT notification_type AS type, count(*) AS events
    FROM notifications, snapshot
    WHERE resolved_at >= trade_day::timestamptz
      AND resolved_at < (trade_day + 1)::timestamptz AND resolved_at <= as_of
    GROUP BY notification_type
)
SELECT jsonb_build_object(
    'day', trade_day, 'as_of', as_of,
    'schema_version', (SELECT max(version_id) FROM goose_db_version WHERE is_applied),
    'invoice_sequence', (SELECT jsonb_build_object('last_value', last_value, 'issued', is_called) FROM sale_invoice_number_seq),
    'posted_sales', to_jsonb(day_sales),
    'payments', coalesce((SELECT jsonb_agg(to_jsonb(day_payments) ORDER BY method) FROM day_payments), '[]'),
    'refunds', coalesce((SELECT jsonb_agg(to_jsonb(refunds_by_method) ORDER BY method) FROM refunds_by_method), '[]'),
    'net_sales', gross - discounts - coalesce((SELECT sum(refund_amount) FROM day_refunds), 0)
                 + coalesce((SELECT sum(refunded_tax_amount) FROM refund_items JOIN day_refunds USING (refund_id)), 0),
    'net_collections', coalesce((SELECT sum(amount) FROM day_payments), 0)
                       - coalesce((SELECT sum(refund_amount) FROM day_refunds), 0),
    'pending_payment_legs', (SELECT count(*) FROM sale_payments WHERE payment_status = 'pending'),
    'pending_refund_legs', (SELECT count(*) FROM refunds WHERE refund_status = 'pending'),
    'duplicate_payment_references', (SELECT count(*) FROM (
        SELECT payment_method, payment_reference FROM sale_payments
        WHERE payment_status = 'confirmed' AND payment_reference IS NOT NULL
        GROUP BY payment_method, payment_reference HAVING count(*) > 1
    ) duplicates),
    'receiving', (SELECT to_jsonb(day_receipts) FROM day_receipts),
    'dated_expenses', (SELECT coalesce(sum(expense_amount), 0) FROM expenses WHERE expense_date = trade_day),
    'stock_differences', (SELECT count(*) FROM stock WHERE physical <> movement_quantity OR physical < 0),
    'stock', coalesce((SELECT jsonb_agg(to_jsonb(stock) ORDER BY product_id, batch_id, storage_location_id, stock_condition)
                       FROM stock), '[]'),
    'active_alerts', coalesce((SELECT jsonb_agg(to_jsonb(open_alerts) ORDER BY type, delivery) FROM open_alerts), '[]'),
    'resolved_alerts_in_day', coalesce((SELECT jsonb_agg(to_jsonb(resolved_alerts) ORDER BY type) FROM resolved_alerts), '[]')
)
FROM snapshot CROSS JOIN day_sales;

COMMIT;
