-- Sanitized store facts for the version 12 migration lifecycle test.
BEGIN;
UPDATE products SET product_status='active', barcode='000105', image_url=repeat('a', 64) || '.png'
WHERE sku='000105';
INSERT INTO stock_batches (batch_id,stock_receipt_id,product_id,batch_number,received_quantity,unit_purchase_cost)
SELECT '00000000-0000-4000-8000-000000000051','00000000-0000-4000-8000-000000000042',product_id,
       'UPGRADE-A',10,80 FROM products WHERE sku='000105';
INSERT INTO stock_balances (product_id,batch_id,storage_location_id,stock_condition,on_hand_quantity,updated_at)
SELECT product_id,batch_id,'00000000-0000-4000-8000-000000000001','saleable',9,'2026-12-24T12:00:00+05:30'
FROM stock_batches WHERE batch_number='UPGRADE-A';

INSERT INTO sales (transaction_id,invoice_number,transaction_date_and_time,sale_status,payment_status,subtotal,
    item_discount_total,invoice_discount,loyalty_discount,total_discount,taxable_amount,tax_amount,additional_charges,grand_total)
VALUES ('00000000-0000-4000-8000-000000000052','UPGRADE-0002','2026-12-24T11:00:00+05:30','posted','paid',
    700,70,0,0,70,630,0,0,630);
INSERT INTO sale_items (sale_item_id,transaction_id,product_id,batch_id,sku,barcode,product_name,unit_of_measure,
    quantity,unit_selling_price,unit_billing_price,unit_cost_at_sale,discount_amount,tax_amount,line_total)
SELECT '00000000-0000-4000-8000-000000000053','00000000-0000-4000-8000-000000000052',
       product_id,batch_id,'000105','000105','Existing Product','piece',2,350,315,80,70,0,630
FROM stock_batches WHERE batch_number='UPGRADE-A';
INSERT INTO sale_payments (payment_id,transaction_id,payment_date_and_time,payment_method,payment_reference,
    payment_amount,payment_status)
VALUES ('00000000-0000-4000-8000-000000000054','00000000-0000-4000-8000-000000000052',
    '2026-12-24T11:00:00+05:30','cash',NULL,530,'confirmed'),
    ('00000000-0000-4000-8000-000000000055','00000000-0000-4000-8000-000000000052',
    '2026-12-24T11:00:00+05:30','card','upgrade:0001',100,'confirmed');
INSERT INTO refunds (refund_id,transaction_id,payment_id,refund_group_id,refund_date_and_time,
    refund_amount,refund_method,refund_status,refund_reason)
VALUES ('00000000-0000-4000-8000-000000000056','00000000-0000-4000-8000-000000000052',
    '00000000-0000-4000-8000-000000000054','00000000-0000-4000-8000-000000000056',
    '2026-12-24T12:00:00+05:30',315,'cash','confirmed','Synthetic partial return');
INSERT INTO refund_items (refund_id,sale_item_id,returned_quantity,refunded_line_amount,refunded_tax_amount,restocked_quantity)
VALUES ('00000000-0000-4000-8000-000000000056','00000000-0000-4000-8000-000000000053',1,315,0,1);
INSERT INTO stock_movements (movement_id,movement_date_and_time,movement_type,product_id,batch_id,storage_location_id,
    stock_condition,quantity_before,quantity_change,quantity_after,unit_cost,reference_number,admin_id)
SELECT m.id::uuid,m.at::timestamptz,m.kind,product_id,batch_id,'00000000-0000-4000-8000-000000000001',
       'saleable',m.before,m.change,m.after,80,m.reference,admin_id
FROM stock_batches CROSS JOIN admin_accounts CROSS JOIN (VALUES
    ('00000000-0000-4000-8000-000000000057','2026-12-24T10:00:00+05:30','receipt',0,10,10,
        'receipt:00000000-0000-4000-8000-000000000042'),
    ('00000000-0000-4000-8000-000000000058','2026-12-24T11:00:00+05:30','sale',10,-2,8,
        'sale:00000000-0000-4000-8000-000000000052:00000000-0000-4000-8000-000000000053'),
    ('00000000-0000-4000-8000-000000000059','2026-12-24T12:00:00+05:30','return',8,1,9,
        'refund:00000000-0000-4000-8000-000000000056:issue:00000000-0000-4000-8000-000000000058')
) m(id,at,kind,before,change,after,reference)
WHERE batch_number='UPGRADE-A' AND username='m03.upgrade';
COMMIT;
