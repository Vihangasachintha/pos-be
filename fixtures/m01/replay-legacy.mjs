import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

// Run against the manually prepared synthetic legacy copy only.
const base = 'http://127.0.0.1:18080/api';
const password = process.env.M01_LEGACY_PASSWORD;
assert.ok(password, 'Set the synthetic legacy password before replay');
const { request, expected } = JSON.parse(await readFile(new URL('./legacy-sale.json', import.meta.url), 'utf8'));
const login = await fetch(base + '/login', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ email: 'm01@example.invalid', password }),
  signal: AbortSignal.timeout(5000),
});
assert.equal(login.status, 200, 'synthetic admin could not sign in');
const { access_token } = await login.json();
assert.ok(access_token);
const headers = { Authorization: 'Bearer ' + access_token, 'Content-Type': 'application/json' };
const productBefore = await fetch(base + '/products/' + expected.product_id, { headers });
assert.equal(productBefore.status, 200);
assert.equal((await productBefore.json()).data.stock_quantity, expected.stock_before);
const response = await fetch(base + '/sales', { method: 'POST', headers, body: JSON.stringify(request) });
assert.equal(response.status, expected.status);
const sale = await response.json();
assert.equal(sale.invoice_number, expected.invoice_number);
assert.equal(sale.payment_method, request.payment_method);
for (const field of ['subtotal', 'discount_amount', 'total_amount']) {
  assert.equal(typeof sale[field], 'string');
  assert.match(sale[field], /^\d+(\.\d{1,2})?$/);
  const [whole, fraction = ''] = sale[field].split('.');
  assert.equal(whole + '.' + fraction.padEnd(2, '0'), expected[field]);
}
assert.equal(sale.sale_items.length, 1);
const [line] = sale.sale_items;
assert.equal(line.product_id, expected.product_id);
assert.equal(line.product.barcode, expected.barcode);
assert.equal(line.quantity, request.items[0].quantity);
const original = await fetch(base + '/sales/' + sale.id + '?with_items=true', { headers });
assert.equal(original.status, 200);
assert.deepEqual(await original.json(), sale);

const invalid = structuredClone(request);
invalid.items[0].quantity = 0.750;
const rejected = await fetch(base + '/sales', { method: 'POST', headers, body: JSON.stringify(invalid) });
assert.equal(rejected.status, 422);
const error = await rejected.json();
assert.equal(error.success, false);
assert.equal(typeof error.request_id, 'string');
const productAfter = await fetch(base + '/products/' + expected.product_id, { headers });
assert.equal(productAfter.status, 200);
assert.equal((await productAfter.json()).data.stock_quantity, expected.stock_after);

console.log(JSON.stringify({
  status: response.status, invoice: sale.invoice_number, transaction_id: sale.id, sale_item_id: line.id,
  payment_method: sale.payment_method, subtotal: sale.subtotal, discount: sale.discount_amount, total: sale.total_amount,
  created_at: sale.created_at, product_id: line.product_id, barcode: line.product.barcode, weighted_quantity_status: rejected.status,
}));
