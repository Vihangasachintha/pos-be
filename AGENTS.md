# Herath SuperPOS • Backend

Read [PROJECT_GUIDE.md](PROJECT_GUIDE.md) first. Apply this guide to the Go API, scheduler, PostgreSQL migrations, queries, integration tests and operational tooling. Read `../fe/AGENTS.md` before changing a contract consumed by the web application.

## Service boundaries

- Inspect the current Go modules, HTTP router, SQL driver, migration tool, OpenAPI, deployment scripts and CI. Prefer existing compatible implementations. For missing components use a modular Go service, explicit contexts and deadlines, typed domain errors, PostgreSQL transactions and a worker mode for scheduled scans.
- Keep HTTP parsing, authentication, use-case orchestration, domain calculations and SQL separate. Pass context and the same transaction explicitly to every participating repository. Check affected rows, iteration errors and commit results. Never return a successful invoice before commit.
- Sales calls inventory issue and return operations. Inventory returns allocations and historical costs without importing sales. Only inventory changes balances. Reporting reads committed facts. Do not introduce a second price calculator, hidden scheduler, inventory writer or independently maintained dashboard totals.
- Parameterize SQL values, allowlist sort and filter fields, bound bodies and page sizes, index actual lookup paths and use a deterministic ID tie-breaker. Avoid per-row queries. Inspect plans on representative synthetic data before adding costly indexes.

## HTTP contract

Treat the following as the proposed `/api/v1` surface. Compare with the existing API and its callers. Maintain a tested adapter for legacy sale payloads. Update OpenAPI, example payloads, generated clients and contract tests together. Do not break old clients during a rename.

| Area | Method and relative path |
| --- | --- |
| Identity | `POST /sessions`, `DELETE /sessions/current`, `GET /me`, `PATCH /me` |
| Visibility | `GET /settings/fields`, `PATCH /settings/fields` with revision |
| Suppliers | `GET /suppliers`, `POST /suppliers`, `PATCH /suppliers/{id}` |
| Products | `GET /products`, `POST /products`, `GET /products/{id}`, `PATCH /products/{id}` |
| Stock | `POST /stock-receipts`, `GET /inventory`, `GET /stock-movements`, `POST /stock-adjustments` |
| Sales | `POST /sales`, `GET /sales`, `GET /sales/{id}`, `POST /sales/{id}/payments`, `POST /sales/{id}/refunds` |
| Expenses | `GET /expenses`, `POST /expenses`, `PATCH /expenses/{id}` |
| Alerts and reports | `GET /notifications`, `PUT /notification-settings`, `GET /dashboard` |

The references do not fix paths for categories, brands, locations, store languages or marking a notification read. Reuse existing contracts or define and test the missing operation explicitly when requested. Keep reads side-effect free.

- Validate actor, operation, object relationships, revision, precision and request shape. Use UUID strings, decimal strings, ISO dates, offset timestamps, stable cursors and a common as-of instant where applicable. Return request IDs and stable machine-readable error codes.
- Distinguish malformed requests (400), expired or missing sessions (401), denied actions (403), missing records (404), stale revisions, changed prices, insufficient stock or key conflicts (409), business validation (422) and temporary unavailability (503). Redact errors and log safe context once.
- Keep lookup IDs, status codes, filter defaults, pagination and field error keys consistent across workflows that share a UI control. Document intentional eligibility differences such as active choices for new receipts and historical choices for inventory filters. The frontend guide owns control presentation and localized labels. [Shared POS controls](../fe/AGENTS.md#shared-pos-controls)
- The Angular client owns skeleton loading and derives it from pending reads. Preserve the distinction between a successful empty response and a read failure so the client can settle into the correct state. Keep placeholder data out of API responses.

## Data model and safe migrations

Preserve the ERD baseline of 22 tables, 190 stored columns and 29 foreign keys. The groups below describe dependency order, not migration filenames. Follow the repository sequence. Use the plan data dictionary on pp. 30–40 for exact column names and constraints.

| Group | Approved tables |
| --- | --- |
| 1. Identity | `admin_accounts`, `admin_sessions` |
| 2. Settings and suppliers | `language_settings`, `field_settings`, `suppliers` |
| 3. Catalogue | `categories`, `brands`, `products` |
| 4. Inventory | `stock_locations`, `stock_receipts`, `stock_batches`, `stock_balances`, `stock_movements` |
| 5. Invoices | `customers`, `sales`, `sale_items`, `sale_payments` |
| 6. Credits | `refunds`, `refund_items` |
| 7. Expenses | `expenses` |
| 8. Alerts | `notification_settings`, `notifications` |

- Use stable UUIDs for entity identifiers where specified by the ERD, workbook snake_case names, restricted deletes, constrained statuses, `numeric(18,2)` for money, `numeric(18,6)` for quantities and unit costs, `numeric(7,4)` for percentage points, `date` for calendar days and `timestamptz` for instants. Reject excess input precision before database rounding. Never use binary floats for business amounts.
- Keep one language settings row, at least one enabled language and an enabled default. Seed only missing registry keys. Preserve admin choices, use stable keys and a versioned placement map, check the revision, and apply a change set atomically. Never erase hidden values through ordinary edits.
- Require a usable supplier or company name. Exclude inactive suppliers from new receipts while preserving past references. Use unique SKU and optional unique nonblank text barcode, translated product name, one base unit, nonnegative list price and minimum stock, and an offer in 0–100%. Preserve leading zeros. Enforce whole pieces and agreed weighted precision. Freeze unit after first movement. Do not auto-merge customers sharing a phone.
- Plan p. 41 proposes `command_receipts`, `audit_events` and `refunds.refund_group_id` outside the approved baseline. Inspect and reuse equivalents. Document the mapping and obtain the applicable schema decision before introducing these additions. Require audit capability from M02, durable replay protection before M05 writers, and safe grouping before split credits in M08. Do not ship an unsafe writer if these guarantees are missing.
- Use additive migrations, safe defaults or nullable staging columns, bounded backfill, reconciliation, then constraints. Keep applied migrations immutable. Test clean install and sanitized upgrade. Flag duplicate codes, missing costs and uncertain dates. Never fabricate opening facts. At a given cutoff per SKU, replay complete history or post one verified opening balance with prior transactions imported as history only. Never do both.

## Safe posting protocol

Apply to receiving, adjustments, sales, collections and refunds. For external settlements use distinct durable phases, each internally atomic.

1. Authenticate and authorize before any replay. Validate request shape, source identities, values, units and precision. Distinguish an operation key from an HTTP trace ID.
2. Inside the transaction claim a unique operation and request key. Bind it to the authenticated actor and a canonical request digest. Serialize concurrent duplicates. Check actor and digest before returning a saved result. Reject mismatches. Return the authorized original result on a completed replay, even if catalogue prices have since changed.
3. Resolve active products and prices consistently. Lock product rows by sorted ID across writers, then affected balances in a deterministic order. Revalidate eligibility, current quote, expected quantity and available stock under lock. Use consistent ordering for original sale lines and payment rows during refunds.
4. Write all related facts, balance changes, movements, redacted audit and durable command result in the same transaction. Enforce uniqueness and invariants in PostgreSQL as well as in Go. On failure roll back every local effect. On a lost response or uncertain commit recover with the same key.
5. For deadlock or serialization failure, roll back and retry the whole command with a bounded policy and the same key. Keep network calls outside locks. Reconcile a confirmed external payment lacking a local invoice by its original reference. Never repeat an ambiguous charge.

## Inventory invariants

- Keep preferred supplier on the product and actual supplier on the receipt. Supplier billing date, physical arrival time and batch expiry are separate. Enforce unique supplier and invoice pairs when present. Accept positive quantities and nonnegative costs. Reject or hold expired arrivals. Post receipt, batches, balances and signed movements together.
- Seed a permanent default location. Store English, Sinhala and Tamil location names on the same location record. Require at least one name. Block deactivation with stock. With location hidden, use the default for new receipts, aggregate existing stock and require explicit location resolution for ambiguous adjustments.
- Uniquely identify each balance by product, batch, location and condition (`saleable`, `held`, `damaged`). Enforce batch-product agreement across balances, movements and sale items. Record nonzero signed changes, actor, cost, time, source reference and required reasons. Enforce `before + change = after` and nonnegative balances. Never overwrite historical movements.
- Damage and holds use paired movements. Disposal removes physical units from their actual condition. A count correction compares the locked expected quantity with the submitted expectation. Reject stale values and missing counts. Correct mistakes through linked offsets or the original sale's credit flow.
- Physical stock includes all conditions. Available stock includes only positive saleable quantities for active products with null expiry or expiry strictly after today's Colombo date. Block expired lots immediately, independent of the worker. Allocate earliest valid expiry first, null last, then receipt time and stable ID. Split sale items by batch and issue a movement per location with its line reference.
- Out means zero available. Low means positive and at or below minimum. In stock means above minimum. Treat inactive items separately. Include zero-balance SKUs. Value physical stock at historical batch cost, retail stock at current billing price times available units. Never add damaged value twice or sum incompatible units. For one SKU in the selected scope, average unit cost equals carrying cost divided by physical units. Return unavailable when physical stock is zero. Nearest expiry uses positive saleable balances with future dates.

## Prices, payments and returns

- Compute totals server-side. Ignore client cost, balances and totals as authority. Use exact decimal arithmetic. The plan uses positive half-up rounding at defined boundaries and exact reversal of posted values. Verify approved tax treatment, inclusive pricing, rounding, fees and eligibility before production. Test-only tax assumptions must remain isolated.
- Billing unit price is `round(list × (1 − offer / 100), 2)`. Subtotal sums rounded list extensions. Item discount equals list extension less billed extension. Apply invoice and loyalty discounts once to eligible remainders. Allocate proportionally by largest remainder with stable line ID tie-breaks. Reconcile cents across batch splits.
- For the proposed additive convention, line total equals list extension less all allocated discounts plus line tax. Grand total is line totals plus charges. Block negative results. Preserve invoice number, item name, SKU, barcode, unit, batch, quantity, prices, cost, discounts and tax as sold. Only an unpaid draft can be voided. Use linked credits for posted sales.
- A walk-in has a null customer ID. Customer contact comes from the current authorized record. Loyalty points are snapshots. Store positive applied payments excluding change. Enforce method plus provider-qualified reference uniqueness when present. Only confirmed legs count as paid. Lock the invoice on later collection and validate remaining due.
- Outstanding equals `max(0, grand total − confirmed payments)` before credits. Keep sale, payment and refund states separate. A refund does not reopen a paid invoice. Never authorize card or QR payments inside this release.
- For a refund, lock original lines and payments. Verify both belong to this invoice and each refund/line pair is unique. Require a reason. Subtract pending and confirmed reservations from remaining quantity, value and tax eligibility. Limit each leg to its unused confirmed payment. Use original allocations and cost. Let the final eligible credit absorb the rounding remainder.
- Preflight all split legs as one group and reserve atomically. Allocate physical quantity once on the first leg. Other legs carry value only. Persist each verified settlement once. A definitive failure releases its unused reservation. Keep uncertain amounts reserved and reconcile partial success before replacing a failed leg.
- Hold received goods outside saleable stock until all legs settle. Finalize the physical return exactly once. Require `0 ≤ restocked ≤ returned`. Route physically received unsaleable units to held or damaged stock. Never credit a unit or its tax twice.

## Reporting and alerts

- Use one as-of instant and half-open local day intervals. Count posted invoices once even across many items or methods. Filter using existence or preaggregated facts to prevent join multiplication. Item count is distinct products after batch splits. Average ticket uses original grand totals divided by distinct posted invoices. Return unavailable for an empty denominator.
- Gross sales use posted list subtotals. Net sales subtract total discounts once and confirmed merchandise credits excluding refunded tax by refund date. Daily revenue follows net sales. Net collections use confirmed payments by payment date less confirmed refunds including tax by refund date. Gross profit uses historical issued costs and eligible returned costs. Keep stock loss separate. Missing historical cost makes affected profit unavailable.
- Daily expenses use expense date, including unpaid entries. Require a positive amount and paid timestamp when paid. Only unpaid dated bills can be due. Due soon includes today through the lead window. Overdue is strictly before today. Dashboard counts distinct near-expiry products. Inventory counts distinct batch IDs across locations.
- Evaluate low stock at or below the threshold on posting. Check future near-expiry and expiry-day events for positive remaining stock, and unpaid expense deadlines at local midnight, startup and periodic recovery. Recheck before delivery. Use per-admin preferences and enabled language, nonnegative day windows and in-app delivery.
- Enforce exactly one subject (product, batch or expense) and one unresolved event per recipient, type and subject, including under competing workers. Use partial unique indexes as appropriate. Reading and resolution are independent. Resolve obsolete events on recovery, depletion, payment or state transition.

## Security, verification and recovery

- Use maintained Argon2id password hashing with unique salts, rate limits, generic failures and controlled bootstrap. Rotate opaque session tokens at sign-in, persist digests only, enforce expiry, revoke on logout and invalidate old sessions after password changes. Use Secure, HttpOnly, SameSite cookies over HTTPS, CSRF protection and restricted origins. Recheck active accounts and record access on each protected request.
- Separate migration and runtime credentials. Audit settings, sign-in outcomes, denials, adjustments and refunds with redacted metadata. Exclude raw cards, CVV, PIN, track data, processor payloads, tokens and secrets. Validate image type, size and decoded dimensions, re-encode and assign controlled names.
- Use the project's pinned toolchain. Format changed Go files, run `go vet ./...` and `go test ./...` from each affected module and use `go test -race ./...` where supported for concurrency changes. Run relevant migration, integration and contract suites against isolated PostgreSQL matching the deployment major version.
- Exercise plan T01–T20 as applicable and the root fixtures. For posting changes test forced rollback, identical and conflicting replays, lost responses, concurrent last-unit sales and refunds, stale counts, interrupted split settlement, midnight expiry and duplicate workers. Reconcile movement sums, line totals, payment applications, credit allocations and alert subjects.
- For load testing use 10,000 products, 100,000 invoice lines and five concurrent users over a warmed ten-minute run. Proposed LAN p95 goals are lookup under 300 ms, a 20-line sale commit under 1 s excluding provider time and filtered pages or dashboard under 2 s. Target in-app alerts within five minutes of detection. Report the measured setup and results.
- For release work verify encrypted independent backups, continuous WAL archiving, images and configuration. Exercise an isolated restore against proposed 15-minute data-loss and 60-minute recovery objectives. Keep one active writer and one configured scheduler at cutover. After new paid sales, preserve evidence and use compatible rollback or forward repair with reconciliation. Never overwrite newer trading data with an old snapshot.

## Backend commit handoff

- Follow the [manual phase commit handoff](PROJECT_GUIDE.md#manual-phase-commit-handoff). Inspect backend Git status, staged changes and recent commits with read-only commands. If the feature is already committed, report its SHA and subject. Approval of one phase applies only to that phase.
- When asked for a message, give a copy-ready **Backend (`be`)** block with a lowercase phase ID, an imperative subject and a body. Describe the relevant Go API, SQL, migration, contract or integration changes, the behavior they provide and the checks that passed.
- For an approved phase, give exact PowerShell commands from the workspace root using `git -C .\be`. Put scoped staging and staged-diff review before the separate commit command. For mixed files such as `docs/superpos/PROGRESS.md`, scope staging to the approved lines. The owner runs the Git write commands.
