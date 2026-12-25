# Herath SuperPOS | Development phases

**First release · Single store · Implementation companion to Development Plan v1.0**

Begin with M01. Complete one milestone at a time. Each has an entry condition, implementation sequence and a demonstration that determines whether the next milestone is safe. The PDF estimates 12 five-day weeks for one developer and 10 reserve days. Treat these as estimates. A date alone never opens a gate.

## Using this plan with Codex

1. Merge the starter kit into the repository root. Compare any files with the same name first. Preserve local instructions and reconcile conflicts. Keep the three AGENTS.md files at the root, in frontend and in backend respectively.
2. Paste the contents of `docs/superpos/FIRST_PROMPT.txt` into Codex. The first run should produce runnable development infrastructure and evidence. Business workflows begin in M02.
3. Check `docs/superpos/PROGRESS.md` against the evidence. For later runs use the continuation prompt at the end. Resume an incomplete milestone before moving to its dependents.
4. If the code already implements a feature, preserve it and prove it passes. Record gaps and change only what the milestone requires. Never mark an external review, owner decision or live test complete on someone else's behalf.

| Phase | Entry | Workflows | Demonstration |
| --- | --- | --- | --- |
| M01 | Repository access | All | Reproducible baseline and verified migration strategy |
| M02 | M01 | P01–P02 | A revoked session loses access |
| M03 | M02 | P03–P04 | Stale settings fail and supplier history survives |
| M04 | M03 | P05–P07 | Product created with zero stock |
| M05 | M04 | P07–P08 | Two batches survive a retry exactly once |
| M06 | M05 | P09–P10 | Ledger reconciles and expiry blocks issue |
| M07 | M04 and M06 | P11 | Two competing sales produce one final-unit purchase |
| M08 | M07 | P12–P13 | Original paid invoice survives a partial credit |
| M09 | M02 and M06 | P14–P15 | Missed scans recover without duplicate alerts |
| M10 | M08 and M09 | P16 and lists | Every metric matches its filtered records |
| M11 | M10 | All | Tested release candidate and restored store |
| M12 | M11 and authorized pilot window | All | Signed opening and closing totals, support handover |

For one developer, use the order shown. M09 may proceed independently of M07–M08 once its own prerequisites pass. M10 needs both branches. Preserve the M01–M12 numbering in changes and evidence.

## What governs every phase

**Source map.** Read the root guide and both area guides before shared work. The kit keeps the original references in `docs/superpos/source/`, with download suffixes removed. Use the development plan for scope and behavior, the Fields workbook for exact field names and placements, the Complete ERD and plan pp. 28–41 for physical design, and the Quick Guide for orientation. Use V32 and its five reference images for UI decisions only. Preserve compatible existing behavior. Record conflicting evidence and any dated approved override. Stop only the affected change for unresolved money, data loss, permission or policy issues.

**Searchable references.** `plan-text.txt` indexes all 54 PDF pages. Check the PDF for visual tables. `fields-reference.json` mirrors the workbook with original row numbers and a derived placement key matched by unique field label. Verify its workbook hash before use. Replace derived files when the source changes. Use stable keys at runtime. The workbook has 22 tables, 190 columns, 170 switches and 310 placements. Preserve all 48 calculation occurrences across 44 identifiers. The repeated keys are `total_products`, `available_stock`, `nearest_expiry_date` and `stock_status`. Share implementations and test each use. The ERD specifies 29 foreign keys.

**Release boundary.** One Sri Lankan supermarket, named administrators in one role, LKR and Asia/Colombo. English, Sinhala and Tamil throughout. Keep existing checkout integrations. P11 is API-only. Defer a new till UI, offline sales or synchronization, gateway authorization, branch transfers, purchase approvals, new roles, external messages and a points wallet. If the store host fails, block posting, retain only safe drafts and resolve uncertain submissions with the same operation key.

**Delivery sequence.** For each implementable slice, define the success and failure examples first. Specify OpenAPI and test the contract. Apply reviewed additive migrations, constraints and indexes. Implement repository, domain service, handler, generated client, page, translations and operator notes as applicable. Test fresh install and upgrade, verify actual persistence, then capture evidence. Keep incomplete routes disabled. Use one migration sequence and a single owner per contract. Never rewrite an applied migration or hand-edit generated clients.

**API conventions.** Paths below are proposals relative to `/api/v1`. Keep compatible routes and a tested adapter for existing sales. Define missing operations explicitly in OpenAPI when their phase arrives. Send UUIDs and codes as strings, decimals as exact strings, calendar dates as ISO dates and instants with offsets. Return a request ID and localizable code. Handle 400 malformed, 401 reauthenticate, 403 denied, 404 missing, 409 conflict, 422 field validation and 503 unavailable. Keep a trace ID separate from an operation key. Parameterize queries, allowlist sort and filter fields, bound input sizes and paginate with a stable ID tie-breaker.

**Storage and ownership.** Prefer the existing compatible stack. For new work use strict Angular, one modular Go service with a scheduled worker mode, private PostgreSQL and a common HTTPS origin. Identity owns accounts, Settings owns preferences and visibility, Catalogue owns products and suppliers, Inventory exclusively writes quantities, Sales orchestrates invoices and credits, Expenses owns bills, Alerts owns event state and Reporting reads committed facts. Use numeric(18,2) for money, numeric(18,6) for quantities and unit costs, numeric(7,4) for percentage points, date for calendar days and timestamptz for instants. Reject excess precision before storage. Preserve text identifiers and leading zeros. Restrict deletes of referenced facts.

**Every posting from M05 onward.** Authenticate, authorize and validate before replay. Within one transaction claim the unique operation and key, bind actor and canonical payload digest, serialize duplicates and reject mismatches. Return the original authorized result on exact replay before recalculating current prices. Lock products in sorted ID order, then balances in deterministic order. Lock original lines and payments consistently for credits. Recheck current eligibility under lock. Use one transaction across all repositories for local effects, redacted audit and saved result. Verify commit before success. Roll back on failure and retry deadlocks only with bounded whole-command retries. Keep external calls outside locks. Recover a lost response using the original key. Reconcile an uncertain external charge by its reference before any new attempt. Exercise duplicate, conflict, loss, forced failure and concurrency cases for every writer.

**Every UI phase.** Use V32 walnut navigation, Graphite and Pearl tokens, restrained orange focus, typed forms and generated services. Keep scanner input, IME composition, keyboard flow and accessible focus. Load settings before protected forms. Use server-side filters, stable pagination, full-result totals and explicit loading, empty, no-match, forbidden, failed and retry states. Ignore old search responses. Keep drafts on validation failure and focus the first error. Disable duplicate submissions and wait for confirmed writes. Keep configuration recovery accessible. Match locale keys across en, si and ta. Use complete messages, script-capable fonts and translated errors, statuses and confirmations. Do not translate identifiers or free-form names. For stored translated labels prefer the selected enabled language, then store default, then first nonblank value. Flag missing reviewed copy.

**Evidence for every phase.** Discover actual commands from manifests, README and CI. Run formatting, builds, lint, type checks, Go vet and tests, relevant race checks, real PostgreSQL integration, contract generation drift, locale parity and browser tests as applicable. Test the affected failure paths. Record the commit or working tree, inputs, expected and actual values, commands, exit results, evidence paths, reviewer and pending items. Label unavailable checks. Mock responses cannot prove integration. Keep production data, secrets and raw payment evidence out of artifacts.

## M01 · Baseline and contracts

**Entry** — Repository access. Cover P01–P16. Read plan pp. 3–6, 16–29, 41, 44 and 49–51. This is the first Codex task.

| Work step | Implement or investigate | Evidence to retain |
| --- | --- | --- |
| 1. Inventory | Inspect Git status, toolchains, CI, routes, callers, SQL, deployment, tests and legacy writers. Map each workflow to existing, partial, absent or unknown. | Baseline report with paths, versions, initial test failures and owners |
| 2. Trace | On an isolated sanitized fixture trace one invoice to product, customer if present, payment, batch, movement and balance. Compare old identifiers, days, counts, sums and references. Quarantine duplicates, missing costs and uncertain dates. | Redacted example, before/after counts, old-to-target mapping and gaps |
| 3. Decide | Record the policy decisions below with date, status, owner, example, risk, affected test and migration impact. | Decision log with explicit pending items |
| 4. Build | Pin compatible runtimes and dependencies. Establish local database, minimal API readiness, Angular build, worker entry point where needed, test runner, contract checks and CI. Create fixtures and migration plan. | Working code, environment template, lockfiles, README and repeatable checks |
| 5. Rehearse | Start from a clean working copy, run applicable checks and replay the isolated legacy request if supplied. Compare response and read-back effects. Identify the first M02 test. | Run log, deviations, decision status and M01 gate |

**If the repository is empty.** Create only the missing minimal buildable foundation under the existing guide directories. Generate into a temporary directory if a scaffold would overwrite a guide. Provide isolated PostgreSQL startup with readiness, a Go health endpoint that reports database failure safely, an Angular build and smoke check, and a tested migration runner on an isolated test schema. Use a synthetic harness. Do not create fake business routes, a mock dashboard, credential defaults or all 22 business tables. If a legacy endpoint is expected but unavailable, record the missing payload and evidence. Only a confirmed greenfield scope can retire that requirement.

**Owner decisions.** Confirm the existing sale integration and identifiers, invoice numbering, field aliases, actual versus preferred supplier, location default, billing and arrival dates, piece and weight precision, price and discount eligibility, tax inclusion and rounding, fees, expiry, returns and external settlement evidence. Confirm alert windows, supported deployment, pilot downtime and recovery expectations. Choose one opening method per SKU and cutoff. Either replay full history or post one verified opening by batch and condition with older sales imported as history only. Never combine them for the same opening.

**Technical decisions.** Map existing safeguards or propose `audit_events` by M02, `command_receipts` before M05 and `refunds.refund_group_id` by M08. Document equivalents, constraints and approval. These sit outside the 22-table baseline. Include settings and entity revision strategies. Keep writers disabled if their guarantees are missing.

**Deliverables.** Reuse equivalent repository paths or add baseline, mapping and decisions under `docs/superpos/`, OpenAPI under the existing contract directory, isolated fixtures and test scripts, local start instructions and CI. Include P11 request, response and error examples. Verify decimal strings, duplicate behavior expectations and the fixtures in the acceptance section. Separate target examples from observed legacy behavior.

**Exit** — A clean setup runs. The source-to-target map, owner decisions and scope are accepted. Legacy replay is evidenced or its inapplicability is explicitly confirmed. No unresolved ID mapping can reach a writer. Stop after reporting M01.

## M02 · Accounts, session security and the V32 shell

**Entry** — M01 passed and audit design resolved. P01 `/login`, P02 `/account`. Plan pp. 7, 15, 30 and 45.

1. Adapt `admin_accounts` and `admin_sessions`. Support controlled bootstrap, normalized unique username, active/locked/disabled state and protection for the last active administrator. Use salted Argon2id and rate limiting. Audit login outcomes and denials without secrets.
2. Implement `POST /sessions`, `DELETE /sessions/current`, `GET /me` and `PATCH /me`. Rotate opaque tokens, persist only digests, enforce expiry, revoke on logout and invalidate old sessions on password changes. Use Secure, HttpOnly, SameSite cookies, CSRF protection and restricted origins. Recheck active actor and object access on each request.
3. Build protected navigation, the two V32 themes, locale infrastructure and generic login errors. Only redirect to safe local routes. Edit name, contact and preferred language. Keep ID, username, status and last sign-in read-only. Require reauthentication for sensitive changes. Clear caches on logout or expiry.
4. Test unauthorized, disabled, locked, expired and revoked sessions, invalid CSRF, unsafe redirects and logout followed by Back. Verify language survives sign-in and locale changes preserve drafts and focus.

**Exit** — T01 passes in all three languages. A replayed session cannot access protected data. Provide HTTP and browser evidence with secrets removed.

## M03 · Field settings, languages and suppliers

**Entry** — M02 passed. P03 `/settings/fields`, P04 `/suppliers`. Plan pp. 7–8 and 31–32.

1. Add `language_settings`, `field_settings` and `suppliers`. Require one store settings row, at least one enabled language and an enabled default. Seed only missing field keys, initially On. Preserve administrator choices. Use reviewed translations and version the 310-placement map.
2. Implement `GET/PATCH /settings/fields` with an atomic revision comparison. Specify store language operations if missing. Provide grouped search, affected-page preview, save, cancel and confirmed reset. A stale tab retains its edits and offers comparison. Refresh cached forms, filters and summaries.
3. Hide every linked control, filter, search and detail for disabled keys. Omit hidden values on ordinary edits and preserve history. Use safe defaults for required fields or block just the invalid create action with a link to settings. Hiding a value never grants access or changes a calculation.
4. Implement `GET/POST /suppliers` and `PATCH /suppliers/{id}` with revision checks. Add list, details, create, edit, deactivation and shared lookup. Require a person or company name. Search by name, company, normalized phone and email. Warn about duplicates. Preserve leading zeros and history. Prevent new purchases from inactive suppliers.

**Exit** — T17 rejects stale changes. Verify the T18 registry and separate `phone_number` from `admin_phone_number`. Start T02 and T03 here. Complete their receiving and history checks in M05 and all rendered placements in M10.

## M04 · Catalogue, product search and pricing

**Entry** — M03 passed. P05 `/products/setup`, P06 `/products`, P07 `/products/new` and `/products/{id}/edit`. Plan pp. 8–9, 19 and 32–33.

1. Add `categories`, `brands` and `products` in dependency order. Specify missing category and brand contracts. Require at least one translated category label and one name per brand. Normalize case and whitespace for duplicate checks. Preview reassignment and block deletion of referenced records.
2. Implement `GET/POST /products` and `GET/PATCH /products/{id}`. Require usable product name, unique SKU, base unit, nonnegative price and minimum level, and an offer in 0–100%. Store optional nonblank unique barcodes as text. Require whole pieces, enforce approved weight precision and lock the unit after first movement.
3. Support translated names and descriptions, preferred supplier, status and images. Validate type, size and decoded dimensions. Re-encode with controlled filenames on backed-up storage. Show exact SKU/barcode matches first, then multilingual names. Filter by category, brand, status and available stock status as implemented.
4. Build one server pricing function. Billing unit price equals list price multiplied by (1 − offer/100), rounded to cents using the agreed rule. Show both prices and use the same calculation for previews and sales. A product may exist without stock. Connect initial batch entry only through M05.

**Exit** — T04 preserves a leading-zero code and rejects duplicates. Verify a 350.00 item at 10% shows 315.00, a new product has zero stock, invalid quantities fail and no catalogue endpoint assigns inventory. Recheck unchanged historical pricing in M08.

## M05 · Locations, receipts and batch posting

**Entry** — M04 passed and durable replay protection approved and available. P07 batch section and P08 `/inventory/receive`. Plan pp. 9–10, 34–35, 41 and 44.

1. Create or adapt `stock_locations`, `stock_receipts`, `stock_batches`, `stock_balances` and `stock_movements`. Seed a permanent default location. Store English, Sinhala and Tamil names on one location ID. Require at least one name and enforce uniqueness within each language. Block deactivation with stock. Specify location operations and revision handling. [Location translation decision](M01_DECISIONS.md#storage-location-translations--2026-12-25)
2. Implement `POST /stock-receipts` for one or more product and batch rows, including verified openings. Capture actual supplier, bill reference and date, arrival instant, product, batch number, expiry, quantity, cost and location. Enforce unique supplier/invoice pairs when present. Reject inactive suppliers, invalid dates, nonpositive quantity and negative cost. Apply approved reject-or-hold policy for expired arrivals.
3. Apply the shared posting protocol. Atomically write receipt, batches, balances, signed movements, audit and replay result. Enforce batch/product agreement and a unique balance per product, batch, location and condition. Record before, change, after, cost, actor, time and reference. Require nonzero movement and nonnegative result.
4. Add multirow receiving and optional product-to-receiving handoff. Keep product save and receipt result distinguishable. With Storage Location off, hide its children and use the default on new receipts. Preserve historic locations.

**Exit** — Complete T02 and T03. Run T05 and T13 against PostgreSQL. Replay the second receipt, race identical requests and inject failures before balance update and after the first movement. Verify no orphan or duplicate records, 15 units, LKR 1,300.00 cost and movement sums matching every balance.

## M06 · Inventory, corrections, issue and return

**Entry** — M05 passed. P09 `/inventory`, P10 `/inventory/movements`. Plan pp. 10–11, 35 and 43.

1. Implement `GET /inventory` and `GET /stock-movements`. Group by SKU, include zero-balance products and expand to receipt, batch, location and condition. Filter receipt supplier, location and dates before aggregation. Support code, name, batch, category, brand, expiry, status and update filters. On movements include type, date and reference, newest first. Link original sources and display units, actor, reason and signed quantity.
2. Sum physical stock over all conditions. Available stock requires active SKU, positive saleable quantity and no expiry or expiry after today's Colombo date. Show inactive separately. Out equals zero, low is positive up to the threshold and in stock is above. Track held, damaged and expired independently. Count each batch once across locations. Never sum incompatible units.
3. Calculate physical carrying cost using batch cost, available retail value using current billing price and damaged cost as a subset. Average cost is physical value divided by physical quantity for one SKU, undefined at zero. Show earliest future saleable expiry and separate expired stock. Aggregate locations when hidden.
4. Implement `POST /stock-adjustments` with preview, reason, expected quantity and locked recheck. Blank counts are invalid. Reject stale counts with current values. Post paired moves for damage and hold. Dispose from the real condition with supporting note. Correct mistakes with linked offsets. Require a location for ambiguous adjustments.
5. Expose transaction-aware inventory issue and return commands. Allocate earliest valid expiry first, undated last, then receipt time and stable ID. Return batch allocations, location movements and original cost to Sales. Block expired goods at local midnight even if the worker is down. Require original sale linkage and inspection for resale.

**Exit** — Run T04–T06 to the extent available and T19. Two concurrent corrections against the same expected quantity allow only one change. Demonstrate nine physical, eight available and one damaged. Reconcile every bucket and prove issue and return commands roll back with their caller.

## M07 · Atomic sale and payment API

**Entry** — M04 and M06 passed. P11 has no new browser route. Plan pp. 12, 17–19, 36–37 and 41–42.

1. Adapt `customers`, `sales`, `sale_items` and `sale_payments`. A walk-in has null customer ID. Enforce unique nonblank membership numbers without merging by phone. Store loyalty values as snapshots. Preserve the old sale contract through a tested adapter to one writer.
2. Implement `POST /sales` and the later-payment command `POST /sales/{id}/payments`. M08 supplies the collection UI. Validate quantities, enabled items, actor, optional customer and payment evidence. Reject changed quotes for confirmation. Ignore submitted costs, balances and totals as authority.
3. Round list and billed extensions separately. Item discount equals their difference. Apply eligible invoice and loyalty discounts once. Allocate by largest remainder with stable line tie-breaks, including batch splits. Under an approved additive tax policy, line total equals list extension less allocated discounts plus tax. Add charges once to the sum of lines. Prevent negative results. Keep unapproved tax assumptions in tests.
4. In the shared transaction reserve the operation, resolve prices under lock, allocate eligible stock and write a permanent invoice, batch-specific item snapshots, payment legs and one issue movement per location allocation. Freeze original codes, product name, unit, quantity, prices, cost, discounts and tax. Only an unpaid draft may be voided.
5. Count confirmed positive applications excluding change. Require unique method and provider-qualified reference where supplied. Lock invoice on later collection and cap at remaining due. Outstanding equals max(0, grand total − confirmed payments). Return committed invoice identity, totals and due. Preserve unresolved external references for reconciliation.

**Exit** — T07 races two buyers for one unit. Exactly one invoice and issue survive and the loser has no payment. T14 rejects a changed body under the same key with 409. Verify lost-response recovery after a price edit, rollback and duplicate payment rejection. Run the posting portion of T08 and ensure no alternate stock writer remains.

## M08 · History, collections and refunds

**Entry** — M07 passed. Resolve grouping before split credits. P12 `/sales`, P13 `/sales/{id}`. Plan pp. 12–13, 19, 38 and 41–42.

1. Add `refunds` and `refund_items`. Enforce same-invoice ownership of original payments and lines, unique refund/line pairs and one confirmed use of an external refund reference. Implement `GET /sales`, `GET /sales/{id}` and `POST /sales/{id}/refunds`.
2. Search invoice, customer, mobile, product, barcode and payment reference. Filter by local date/time, payment method or status, discount and total range. Use existence queries or preaggregated data. Show one invoice per row, Split for multiple confirmed methods, distinct product count, original total and independent sale, payment and credit states.
3. Display as-sold items, current authorized customer contact or walk-in, payment legs, paid and due amounts, tax, discounts, notes, credits and pending amounts. Connect later payments to M07. Preview remaining entitlement, proposed credit, return quantity, restock, reason and disposition before confirmation.
4. Lock original lines and payments. Deduct pending and confirmed reservations from remaining quantity, amount and tax. Cap each credit at its unused confirmed payment. Use original allocations and cost. Let the final eligible credit absorb rounding cents. Preflight and reserve all split legs atomically. Allocate physical quantity to the first leg only.
5. Save each settlement once. Release only definitively failed reservations. Preserve uncertain legs for reconciliation. Keep returned goods outside saleable stock until all legs settle. Finalize physical return once. Require restocked quantity between zero and returned quantity. Send received unsaleable units to held or damaged. Keep a paid invoice paid.
6. Build sales summary queries using the definitions in M10. Prevent item/payment joins from multiplying revenue or credit totals.

**Exit** — Finish T04 and T08. Run T09, T15 and T16. Verify the basket after a price edit, repeated and excessive credits, cross-invoice rejection, interrupted split settlement and a race for the final returnable unit. Trace each retained amount and returned unit to its source.

## M09 · Expenses, alert preferences and inbox

**Entry** — M02 and M06 passed. P14 `/expenses`, P15 `/notifications`. Plan pp. 14, 39–40 and 44.

1. Add `expenses` before `notification_settings` and `notifications`. Implement `GET/POST /expenses` and `PATCH /expenses/{id}`. Validate description, positive amount, expense date, optional due date and notes. Require paid time for paid entries. Filter by expense date, deadline and payment status. Summarize amount and distinct entries by expense date including unpaid bills.
2. Paid takes precedence. Otherwise distinguish undated, open, due soon, due today and overdue. Due-soon counts include today through the lead window. Overdue means unpaid and strictly before today.
3. Implement `GET /notifications`, `PUT /notification-settings` and an explicit write operation for marking read. Keep reads side-effect free. Configure in-app alerts, enabled locale, nonnegative warning days and switches per administrator. Link each localized message to its product, batch or expense. Reading and resolution are independent.
4. Evaluate threshold crossings on posting, expiry and deadlines at Colombo midnight, startup and periodic recovery. Recheck before delivery. Require exactly one subject and enforce one unresolved event per recipient, type and subject even with competing workers. Resolve obsolete events after replenishment, depletion, payment, correction or transition. Enable scheduled work only after backfill and reconciliation.

**Exit** — T10, T11 and T19 pass across midnight, two workers and a missed scan. Paying a bill leaves spending unchanged. Two batches of one SKU create separate eligible events per administrator without duplicates. Verify reading an alert leaves the underlying condition active.

## M10 · Dashboard and cross-page reconciliation

**Entry** — M08 and M09 passed. P16 `/dashboard` and every supporting list. Plan pp. 15 and 42–44.

1. Implement `GET /dashboard` from committed records. Use a shared as-of instant, local half-open day ranges, consistent filters and server totals. Keep reporting read-only. Use the same queries and definitions for cards and lists.
2. Show daily revenue, daily transactions, daily expenses, products, categories, products near expiry, active suppliers, expenses due soon and overdue. Add recent sales, restocking, expiring lots and upcoming expenses. Link invoices to P13, low stock and batches to P09, bills to P14 and counts to their matching filtered lists. Preserve filters on return. Show update time and allow panel-level retry.
3. Apply V32 to real content. At 1440 × 800 begin with a 240 px walnut sidebar, 20 px workspace gap, 80 px header and a 12-column grid. Use four equal summary cards where appropriate and the guide's responsive layout. Keep all required information reachable. Avoid decorative metrics.
4. Complete the visibility and calculation coverage map. Check all 170 switches, 310 placements and 48 calculation entries in the correct contexts, including re-enabling fields and refreshing older tabs. Update operator and administrator guides.

| Metric | Definition to reconcile |
| --- | --- |
| Gross sales and discounts | Posted list subtotals by sale date and the sum of total discounts once |
| Net sales and daily revenue | Gross less discounts less confirmed merchandise credits excluding credited tax, using refund date for credits |
| Total refunded and collected | Confirmed credits including tax by refund date. Collections equal confirmed applications by payment date less those credits |
| Transactions and average ticket | Distinct posted invoices and original posted grand totals divided by invoice count. Return unavailable for zero invoices |
| Gross profit | Net sales less historical issue cost plus eligible returned cost. Keep stock loss separate. Unknown historical cost makes the affected figure unavailable |
| Outstanding | Sum nonnegative balances at cutoff without reopening paid invoices after credits |
| Stock and deadlines | Compare distinct products and distinct batches separately. Use M06 eligibility and M09 deadline windows |

**Exit** — T12 and full T18 pass in en, si and ta. Repeat T02, T08–T11 and T19. An empty period shows zero counts and a dash for undefined averages. Compare every card with its destination across midnight, multiple pages, split payments and partial failures. Two near-expiry lots of one SKU produce one dashboard product and two inventory batches.

## M11 · Hardening, recovery and staff acceptance

**Entry** — M10 passed. All workflows. Plan pp. 45–53. Use a staging environment isolated from trading.

1. Rehearse a fresh installation and a sanitized upgrade at deployment PostgreSQL major version. Test migration ordering, bounded backfills, constraints, lock duration and rollback. Compare identifiers, row and image counts, receipt ranges, payment references, historical prices, movement totals, active alerts and all money before and after. Require zero unexplained differences.
2. Run T01–T20, compatibility, generation drift, localization, race and integration suites. Rehearse login → product → receiving → API sale → history → refund → expense → alert → dashboard. Require independent review of access, money, stock and destructive migrations. Check cookie handling, account isolation, denied writes, upload validation, redacted logs, private database and separate migration credentials.
3. Check both themes and all locales at 1440×800, 1366×768, 1024×768, 768×1024, 390×844 and 320×640. Test keyboard-only use, modal focus, 200% text, reflow, contrast, reduced motion, forced colors, long labels, scanner/IME and large LKR values. Target WCAG 2.2 AA. Compare settled screens with V32. Record screenshots with synthetic records and fluent Sinhala/Tamil review.
4. Measure 10,000 products, 100,000 invoice lines and five concurrent users over a warmed ten-minute run. Proposed LAN p95 targets are lookup under 300 ms, a 20-line sale commit under 1 s excluding provider time and filtered pages/dashboard under 2 s. Aim for alerts within five minutes of detection. Record environment, measurements and failures.
5. Exercise network loss after commit, worker downtime and disk warnings. Rehearse encrypted independent daily backups, continuous WAL archiving and isolated point-in-time restore with images, configuration and key access. Measure proposed maximum data loss of 15 minutes and recovery of 60 minutes. Verify accounts, recent commits, receipts, inventory and alerts before allowing writes.
6. Have staff execute the training exercise on plan p. 51. Record defects, retests, reviewer, owner acceptance, build digest, schema range, release notes, downtime and rollback steps. Keep the tested candidate immutable.

**Exit** — All critical, language and reconciliation checks pass, all T01–T20 outcomes are recorded, no critical or high-impact defects remain, and restore, rollback, independent review and owner approval are evidenced. Missing human acceptance stays pending.

## M12 · Supervised pilot and handover

**Entry** — M11 passed. Use the exact accepted candidate. Plan pp. 25 and 50–53. Preparing a runbook does not authorize live changes. A named operator and store owner must authorize the actual window and write freeze.

1. Confirm training, fallback, contacts and monitoring. Resolve outstanding payment uncertainty and in-flight receipts. Record the cutoff, previous build and configuration. Freeze writes and stop the old scheduler. Take a final consistent database and image backup.
2. Apply reviewed migrations in order and import only the remaining delta using the approved per-SKU opening method. Reconcile opening counts, money, invoice sequence, payment references and stock. Verify one writer and one configured scheduler.
3. Smoke-test access, three-language lookup, product, stock, historical receipt and inbox. Reconcile a controlled transaction on approved pilot stock. Supervise the first live receipt, inventory change and expense. Compare day-end summaries, payments, stock, physical counts and alerts with opening records and movements.
4. Stop affected writes for unauthorized access, missing paid sales, duplicate charges, negative stock, unexplained differences, corruption or missing recovery media. Before new activity, return to the compatible prior image or restore a clean target while frozen. After a paid sale preserve newer records, reconcile every accepted command and use compatible rollback or forward repair. Never overwrite newer trading data with an old snapshot. Require owner and technical lead clearance before reopening.
5. Assign alarm ownership for readiness, errors, latency, scan heartbeat, stale alerts, ledger drift, archive gaps and disk capacity. Reconcile sales, stock and backup freshness daily. Review alerts, payments, access and slow queries weekly. Test restores monthly and rehearse incidents quarterly. Deliver operating guides, release identity, support rota, incident contacts and recovery procedures.

**Exit** — Owner signs the opening and closing totals and records the pilot decision. A second authorized person can start the system, locate the release, restore in isolation, reproduce the example and reach support. Record actual pilot evidence separately from rehearsal results.

## Shared acceptance fixtures

Use separate synthetic scenarios and a controllable Colombo clock. Store expected and observed outcomes separately. No test assumption sets production tax policy.

| Fixture | Steps | Expected result |
| --- | --- | --- |
| Sale | Two cartons at 350.00 with a 10% offer plus 0.750 kg at 400.00, no tax or fees. Apply 530.00 cash and 400.00 card | LKR 1,000.00 subtotal, 70.00 discount, 930.00 paid, zero due, one invoice and two confirmed payments |
| Partial credit | Change catalogue price. Return one carton on the same day, repeat the key, then attempt two more | One 315.00 credit. Excess fails. Net sales and retained collection each 615.00. Original invoice stays paid and average ticket remains 930.00 |
| Receipt | Receive 10 pieces at 80.00 and 5 at 100.00 in separate batches. Retry the second receipt | Two lots, 15 pieces and 1,300.00 carrying cost. No extra movement |
| Damage | Start again with ten, damage two and dispose of one damaged piece | Nine physical, eight available, one damaged. Repeating a stale count fails |
| Visibility | Two tabs edit Storage Location. Disable, receive, restore, then hide supplier phone | Default used, old locations preserved, stale save rejected, account phone unaffected |
| Calendar | Two batches of one SKU expire tomorrow. Cross midnight with worker stopped and then restart twice | One near-expiry product and two lots before midnight. Block both at local midnight. No duplicate open alerts |

## Reusable prompt for subsequent runs

Replace M02 with the milestone being requested. Use M01 again if it still has unresolved work.

```text
Execute M02 only for Herath SuperPOS. Read the root, frontend and backend AGENTS.md files, docs/superpos/Herath_SuperPOS_Phases.md, docs/superpos/PROGRESS.md and the referenced source sections. Inspect the actual repository and verify prerequisites against evidence. Preserve existing work. If a prerequisite is incomplete, finish safe prerequisite work and identify any remaining blocker before enabling dependent behavior.

Implement the requested phase end to end, including applicable migrations, OpenAPI, backend, generated client, V32 UI, three languages, tests and documentation. Follow that phase's entry and exit conditions. Run the relevant acceptance and failure cases, fix issues within scope and update the tracker with exact commands, results and evidence paths. Distinguish verified results from planned checks. Do not deploy or change live data. Report the gate status, outstanding decisions and next safe task. Stop before the next phase.
```

For M12 this prompt prepares and rehearses the pilot. Live cutover requires separate explicit operational authorization.
