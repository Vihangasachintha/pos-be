# M01 baseline and compatibility

Assessment on 2026-12-20. The root working tree began with the starter documentation and no commits. The supplied implementation paths are `be/` and `fe/`, with their own area guides and independent Git histories. Each existing history holds a single commit containing a title-only README. Both READMEs were locally deleted at inspection. No application manifests, migrations, routes, callers, deployment scripts, tests or sale records were present in these trees. There was no initial build or test suite to run.

The neighboring `../POS System` project identifies itself as a Herath SuperPOS portal. Its observed source was a dirty working tree based on `aea05fa`. Its lockfiles resolved NestJS 11.2.3, Prisma Client 6.7.0 and Next.js 16.3.4. The legacy source assessment and replay refer to that snapshot. The owner still needs to identify the production build, active checkout callers and data to migrate. The Go and Angular foundation belongs to the supplied empty source trees.

## P01–P16 inventory

Paths below are targets from the guides and plan. API routes are relative to `/api/v1`. M01 exposes only `GET /healthz` and `GET /readyz`, with an Angular readiness page at the local web origin.

| ID | Target browser entry or API | Legacy source coverage | Target owner and major records |
| --- | --- | --- | --- |
| P01 | `/login`, `POST /sessions`, `DELETE /sessions/current` | Partial. Next.js login and NestJS bearer login, refresh and logout. | Identity, `admin_accounts`, `admin_sessions` |
| P02 | `/account`, `GET/PATCH /me` | Partial. Profile page and `GET /api/me`. | Identity, account contact and preferred language |
| P03 | `/settings/fields`, `GET/PATCH /settings/fields` | Absent from inspected source. | Settings, `field_settings`, `language_settings` |
| P04 | `/suppliers`, `GET/POST /suppliers`, `PATCH /suppliers/{id}` | Partial. Supplier page and API with name, phone, email and company. | Catalogue, `suppliers` |
| P05 | `/products/setup` | Partial. Brand and category routes, single-language names. | Catalogue, `categories`, `brands`. API paths to be specified |
| P06 | `/products`, `GET /products`, `GET /products/{id}` | Partial. Product page and API with SKU, barcode and aggregate stock. | Catalogue and inventory read models |
| P07 | `/products/new`, `/products/{id}/edit`, `POST /products`, `PATCH /products/{id}` | Partial. Product write endpoints, purchase and selling prices. | Catalogue, product prices and the P08 receiving handoff |
| P08 | `/inventory/receive`, `POST /stock-receipts` | Partial. Generic stock movements can add stock. No receipt or batch model observed. | Inventory, `stock_locations`, `stock_receipts`, `stock_batches`, `stock_balances`, `stock_movements` |
| P09 | `/inventory`, `GET /inventory` | Partial. Quantity on the product and stock movement reads. | Inventory, batches and balances |
| P10 | `/inventory/movements`, `GET /stock-movements`, `POST /stock-adjustments` | Partial. Stock Movements page and `GET/POST /api/stock-movements`. | Inventory, signed movements and balances |
| P11 | `POST /sales`, `POST /sales/{id}/payments` | Partial. `POST /api/sales` verified with one whole-unit, single-method sale. | Sales, customers, invoices, sale lines and payment legs, with Inventory owning adjustments |
| P12 | `/sales`, `GET /sales` | Partial. Sales page, paginated `GET /api/sales` and summary. | Sales read model, one result per invoice |
| P13 | `/sales/{id}`, `GET /sales/{id}`, `POST /sales/{id}/refunds` | Partial. Invoice detail via `GET /api/sales/:id?with_items=true`. No refund or later-payment route observed. | Sales, payments, `refunds`, `refund_items` |
| P14 | `/expenses`, `GET/POST /expenses`, `PATCH /expenses/{id}` | Partial. Expenses page and CRUD with expense date, amount, title and notes. | Expenses, `expenses` |
| P15 | `/notifications`, `GET /notifications`, `PUT /notification-settings` | Absent from inspected source. | Alerts, `notification_settings`, `notifications`. Mark-read path to be specified |
| P16 | `/dashboard`, `GET /dashboard` | Partial. Dashboard and separate sales, expenses and catalogue reads. | Reporting over the committed Sales, Inventory, Catalogue and Expenses facts |

## Source-to-target mapping

The workbook identifies exact stored columns, switches and placement labels. The Complete ERD and Development Plan pp. 28–41 define physical relationships and types. The Quick Guide describes abbreviated relationships and proposed routes. The V32 spec and its five frames define presentation for later UI phases. The workbook digest and mapping totals are checked separately. The baseline has 22 business tables, 190 columns, 29 foreign keys, 48 calculation occurrences across 44 keys, 170 switches and 310 placements. [Workbook check](../../../fe/test/workbook-check.mjs) · [Field mapping test](../../../fe/test/references.test.mjs)

| Potential source evidence | Target and reconciliation rule |
| --- | --- |
| Old SKU, barcode, IDs and translated labels | Resolve stable `products.product_id`. Preserve `sku` and `barcode` as text, and preserve existing translations. Quarantine duplicates and maintain an explicit source identifier crosswalk if a source is supplied. |
| Preferred seller and supplier bill | `products.supplier_id` is the preferred seller. `stock_receipts.supplier_id` identifies the actual vendor. Preserve supplier bill number and date separately from receipt arrival and batch expiry. |
| Location labels, lot codes, quantities and conditions | One `stock_locations.storage_location_name` maps to `storage_location_id`. Allocate stock by stable `batch_id`, product, location and condition. Preserve batch unit cost and separate receipt, balance and signed movement records. |
| Invoice, trade timestamp and customer | `sales.transaction_id` is the UUID. `sales.invoice_number` preserves the printed text. `transaction_date_and_time` is the trade instant, presented in Colombo. Preserve original key mappings and optional customer identity, with null for a walk-in. Avoid merges on phone alone. |
| Historical sale lines, units, prices, discounts and issue lots | `sale_items` carries as-sold SKU, barcode, name, quantity, prices, allocated discounts and historical unit cost. Each issue references the original line and lot. Unresolved historical costs or allocations require owner review. |
| Tender application and provider reference | `sale_payments` links to its sale by `transaction_id`, independent of the payment method and reference. Reconcile confirmed applied amounts, preserve reference strings and capture the provider namespace. |
| Returned item, settlement and disposition | `refund_items` links to the original `sale_items`. `refunds` links to the original sale and payment. Compare reserved and completed value, tax, quantity and restock effects. |
| Visibility and dates | `field_settings.field_key` comes from the workbook. Supplier `phone_number` and account `admin_phone_number` remain independent keys. Display-only date and time aliases share a stored instant. |

## Isolated legacy replay

The source trace used `frontend/src/lib/api/sales.ts`, `backend/src/modules/sales/{sales.controller,sales.service,invoice-number.service}.ts`, `backend/src/modules/sales/dto/create-sale.dto.ts`, `backend/src/modules/stock/stock.service.ts` and `backend/prisma/`. The sale caller submits numeric product IDs, whole-unit quantities, one `payment_method` (`cash`, `card` or `bank_transfer`) and optional `discount_amount`. `X-Request-ID` is for diagnostics. No durable operation key, payment-leg record, customer, batch or location is available in this contract. The nested sale line and ledger reference connect using numeric IDs. Preserve old wire shapes at the legacy edge if the owner confirms those callers. Map to UUIDs without relying on unsafe JavaScript integer conversions for large old IDs. For absent settlement evidence or stock allocations, confirm a policy and quarantine ambiguities before import.

Copied the legacy source and compiled it with its TypeScript toolchain. For the isolated copy only, changed the test process bind address to loopback and used generated synthetic credentials and a fresh PostgreSQL database. The supplied `0001_initial/migration.sql` produced HTTP 500 at login because `admins.token_version` was missing. `prisma migrate diff --from-schema-datasource prisma/schema.prisma --to-schema-datamodel prisma/schema.prisma --script` also identified the missing `revoked_access_tokens` table, indexes and foreign key. Applied the generated difference transactionally only to that disposable database. The source migration remains a gap for any production compatibility or upgrade claim.

Ran [replay-legacy.mjs](../../fixtures/m01/replay-legacy.mjs) with [legacy-sale.json](../../fixtures/m01/legacy-sale.json) against the copy. Read back the same invoice through `GET /api/sales/1?with_items=true` and verified the stored ledger in PostgreSQL.

| Evidence | Before | Observed after |
| --- | --- | --- |
| Invoices, items and movements | 0 / 0 / 0 | 1 / 1 / 1 after one successful sale and a rejected weighted request |
| Invoice and identifiers | Product ID `1`, SKU `000101`, barcode `0000000000101` | HTTP 201, invoice `INV-0001`, sale ID `1`, line ID `1`, original product ID and barcode preserved |
| Money and tender | Two pieces at 350.00, cash, 70.00 basket discount | LKR 700.00 subtotal, 70.00 discount, 630.00 total. The response transmits `"700"`, `"70"` and `"630"`. |
| Ledger and stock | Physical quantity 10 | One `sale` movement of −2, reference `Sale/1`, before 10, after 8 |
| Trade day | — | `2026-12-20T17:13:05.852Z` in HTTP, 2026-12-20 in Colombo. Legacy SQL stores a timestamp without zone. Historical zone semantics require confirmation. |
| Invalid quantity | Weighted quantity `0.750` tried after the successful post | HTTP 422 and no additional invoice, line or movement |
| Payment evidence, customer and lot allocation | The fixture has a cash method on its header | The legacy schema has no independent settlement reference, customer, batch or condition. Owner review is required for any comparable imported records. |

The [P11 draft](../../contracts/p11.openapi.json) and [synthetic fixture](../../fixtures/m01/synthetic.json) describe expected behavior. The draft uses text invoice identifiers, UUID relationships, exact decimals, offset timestamps and separate operation and trace IDs. A first commit returns 201, an authorized identical replay returns the saved receipt with 200, and a changed payload with the same key returns 409. Tests check the schema, examples and exact arithmetic. Runtime replay, settlement and stock posting need M07 integration evidence.

## Migration strategy

The M01 migration establishes only Goose's technical version record. The development and test databases are separate, and the API connects with the development runtime role. The test harness checks clean install, a repeat with no work, forced transactional rollback, and an additive forward upgrade with read-back in a unique test schema.

Use the entity order in the backend guide. Keep applied migration files immutable and choose new versions in sequence. Make changes additive where possible, backfill using stable keys in bounded batches, compare counts and totals, then add or validate constraints. Before enabling import, document one opening-stock method per SKU and cutoff. Either replay complete movement history, or post one verified opening by batch and condition and import older transactions for history only. Quarantine missing references, duplicate codes, uncertain dates and unavailable costs. Reconcile stock, invoices, payment references and money to zero unexplained difference. For an upgrade with newly accepted transactions, retain them and use a compatible rollback or forward repair.
