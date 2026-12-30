-- Synthetic fixture for an empty, isolated test schema.
BEGIN;
CREATE TEMP TABLE load_products ON COMMIT DROP AS
SELECT n, gen_random_uuid() AS id, gen_random_uuid() AS lot,
       'LOAD-' || lpad(n::text, 5, '0') AS code,
       '000' || lpad(n::text, 5, '0') AS barcode
FROM generate_series(1, 10000) AS n;

CREATE TEMP TABLE load_controls ON COMMIT DROP AS
SELECT gen_random_uuid() AS receipt,
       '00000000-0000-4000-8000-000000000001'::uuid AS location,
       (SELECT admin_id FROM admin_accounts ORDER BY username LIMIT 1) AS actor,
       now() - interval '31 days' AS received;

CREATE TEMP TABLE load_invoices ON COMMIT DROP AS
SELECT n, gen_random_uuid() AS id,
       (date_trunc('day', now() AT TIME ZONE 'Asia/Colombo') AT TIME ZONE 'Asia/Colombo')
       - ((n - 1) % 30) * interval '1 day' + interval '1 second' AS sold
FROM generate_series(1, 5000) AS n;

INSERT INTO products (product_id, sku, barcode, product_name_english, product_name_sinhala,
    product_name_tamil, unit_of_measure, unit_selling_price, minimum_stock_quantity, product_status)
SELECT id, code, barcode, 'Fixture product ' || n, 'සහල් ' || n, 'அரிசி ' || n,
       'piece', 10, CASE WHEN n % 100 = 0 THEN 25000 ELSE 3 END, 'active'
FROM load_products;

INSERT INTO stock_receipts (stock_receipt_id, received_at) SELECT receipt, received FROM load_controls;
INSERT INTO stock_batches (batch_id, stock_receipt_id, product_id, batch_number, received_quantity, expiry_date, unit_purchase_cost)
SELECT lot, receipt, id, code, 25000,
       CASE WHEN n % 50 = 0 THEN (now() AT TIME ZONE 'Asia/Colombo')::date + 1 END, 6
FROM load_products CROSS JOIN load_controls;
INSERT INTO stock_balances (product_id, batch_id, storage_location_id, stock_condition, on_hand_quantity, updated_at)
SELECT id, lot, location, 'saleable', 24990, now() FROM load_products CROSS JOIN load_controls;
INSERT INTO stock_movements
    (movement_date_and_time, movement_type, product_id, batch_id, storage_location_id, stock_condition,
     quantity_before, quantity_change, quantity_after, unit_cost, reference_number, reason, admin_id)
SELECT received, 'opening', id, lot, location, 'saleable', 0, 25000, 25000, 6,
       'receipt:' || receipt, 'Synthetic staging count', actor
FROM load_products CROSS JOIN load_controls;

INSERT INTO sales (transaction_id, invoice_number, transaction_date_and_time, sale_status, payment_status,
    subtotal, item_discount_total, invoice_discount, loyalty_discount, total_discount, taxable_amount,
    tax_amount, additional_charges, grand_total)
SELECT id, 'LOAD-' || n, sold, 'posted', 'paid', 200, 0, 0, 0, 0, 200, 0, 0, 200 FROM load_invoices;
INSERT INTO sale_payments (payment_id, transaction_id, payment_date_and_time, payment_method,
    payment_amount, payment_status)
SELECT gen_random_uuid(), id, sold, 'cash', 200, 'confirmed' FROM load_invoices;

CREATE TEMP TABLE load_lines ON COMMIT DROP AS
SELECT gen_random_uuid() AS line, i.id AS invoice, i.sold, p.id, p.lot, p.code, p.barcode,
       p.n, row_number() OVER (PARTITION BY p.n ORDER BY i.sold, i.n) AS issue
FROM load_invoices i
JOIN load_products p ON (p.n - 1) / 20 = (i.n - 1) % 500;

INSERT INTO sale_items (sale_item_id, transaction_id, product_id, batch_id, sku, barcode, product_name,
    unit_of_measure, quantity, unit_selling_price, unit_billing_price, unit_cost_at_sale, discount_amount,
    tax_amount, line_total)
SELECT line, invoice, id, lot, code, barcode, 'Fixture product ' || n, 'piece', 1, 10, 10, 6, 0, 0, 10
FROM load_lines;

INSERT INTO stock_movements
    (movement_date_and_time, movement_type, product_id, batch_id, storage_location_id, stock_condition,
     quantity_before, quantity_change, quantity_after, unit_cost, reference_number, admin_id)
SELECT sold, 'sale', id, lot, location, 'saleable', 25001 - issue, -1, 25000 - issue, 6,
       'sale:' || invoice || ':' || line, actor
FROM load_lines CROSS JOIN load_controls;
COMMIT;
ANALYZE;
