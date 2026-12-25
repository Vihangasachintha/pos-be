# Herath SuperPOS | Progress and evidence

This register records observed verification and outstanding acceptance. Keep the original plan unchanged. Use pending, in progress, blocked, verified or accepted. Attach a path to every claim and keep sensitive data out of this file.

| Phase | Scope | Status | Evidence and outstanding decision |
| --- | --- | --- | --- |
| M01 | Baseline and contracts | Accepted | Owner accepted the documented development baseline on 2026-12-24. [Verification](#m01-prerequisite-recheck--2026-12-24) · [Decision record](M01_DECISIONS.md) |
| M02 | Accounts, session security and the V32 shell | Accepted | Owner confirmed M02 complete on 2026-12-24. P01–P02 and T01 passed locally in all three languages. [M02 run record](#m02-run-record--2026-12-24) |
| M03 | Field settings, languages and suppliers | Verified | Local exit gate passed on 2026-12-24. [M03 run record](#m03-run-record--2026-12-24) |
| M04 | Catalogue, product search and pricing | Accepted | Owner confirmed M04 complete on 2026-12-24 after the local exit gate passed. [M04 run record](#m04-run-record--2026-12-24) |
| M05 | Locations, receipts and batch posting | Accepted | Owner confirmed M05 complete on 2026-12-25. T02, T03, T05 and T13 passed for the M05 scope. [Acceptance](#m05-owner-acceptance--2026-12-25) · [Completion evidence](#receipt-posting-completion--2026-12-25) |
| M06 | Inventory, corrections, issue and return | Pending | — |
| M07 | Atomic sale and payment API | Pending | — |
| M08 | History, collections and refunds | Pending | — |
| M09 | Expenses, alert preferences and inbox | Pending | — |
| M10 | Dashboard and cross-page reconciliation | Pending | — |
| M11 | Hardening, recovery and staff acceptance | Pending | — |
| M12 | Supervised pilot and handover | Pending | — |

## Acceptance register

Follow the exact scenarios on plan pp. 47–48. Repeat the full set in M11. The phase column identifies where coverage starts or spans workflows.

| ID | Scenario | Phase numbers | Result and evidence |
| --- | --- | --- | --- |
| T01 | Session revocation and language | 02 | Passed in English, Sinhala and Tamil. Saved preferences survived sign-in, former cookies returned HTTP 401, and Back exposed no cached profile. [API test](../../internal/httpapi/identity_integration_test.go) · [Browser test](../../../fe/test/browser/identity.spec.ts) |
| T02 | Storage Location round trip | 03, 05, 10 | The M03 two-session checks passed. A new receipt used Main Store with Storage Location off. Restoring visibility showed both the default and the earlier receipt's original location. [Settings API](../../internal/httpapi/administration_integration_test.go) · [Receipt posting API](../../internal/httpapi/receipt_posting_integration_test.go) |
| T03 | Supplier history and classification | 03–05 | Passed. Supplier deactivation preserved the actual supplier on the posted receipt and allowed its exact replay. A new receipt for the inactive supplier failed. Earlier supplier search and category checks also passed. [M04 API](../../internal/httpapi/catalogue_integration_test.go) · [Receipt posting API](../../internal/httpapi/receipt_posting_integration_test.go) |
| T04 | Leading-zero barcode and immutable sale price | 04, 06, 08 | M04 portion passed. The API and browser preserved leading zeros and rejected duplicates. A new SKU showed zero stock. LKR 350.00 at 10% quoted LKR 315.00 and a later catalogue edit to 20% quoted LKR 280.00. Inventory and as-sold price verification remain assigned to their later phases. [API](../../internal/httpapi/catalogue_integration_test.go) · [Browser](../../../fe/test/browser/catalogue.spec.ts) |
| T05 | Receipt replay and value | 05–06 | Passed the M05 posting checks. A replay and two concurrent identical submissions produced one result for the second receipt. PostgreSQL reconciled 15 units, LKR 1,300.00 carrying cost, and each balance against movements. P09 inventory filtering remains in M06. [Receipt posting API](../../internal/httpapi/receipt_posting_integration_test.go) |
| T06 | Damage, disposal and stale count | 06 | Pending |
| T07 | Final-unit race and lost response | 07 | Pending |
| T08 | Split-payment search and totals | 07–08, 10 | Pending |
| T09 | Partial credit and replay | 08, 10 | Pending |
| T10 | Expense reminder resolution | 09–10 | Pending |
| T11 | Worker restart at expiry | 09–10 | Pending |
| T12 | Dashboard drill-downs and empty period | 10 | Pending |
| T13 | Receipt rollback | 05 | Passed. Injected failures before the first balance insert and after the first movement left no receipt, batch, balance, movement, audit or command row. The same key posted successfully after recovery. [Rollback API](../../internal/httpapi/receipt_posting_integration_test.go) |
| T14 | Same key with different payload | 07 | Pending |
| T15 | Interrupted split refund | 08 | Pending |
| T16 | Concurrent final-unit credit | 08 | Pending |
| T17 | Stale settings revision | 03 | Passed. Stale writes returned HTTP 409 and one of two concurrent writers committed. The browser retained the draft and offered comparison and rebase. [API](../../internal/httpapi/administration_integration_test.go) · [Browser](../../../fe/test/browser/administration.spec.ts) |
| T18 | All switches and placements | 03, 10 | M03 portion passed. All 170 switches toggled and restored, all 310 mapped occurrences matched the workbook, and the supplier phone switch left Account phone visible. Rendered coverage across later workflows is due in M10. [API](../../internal/httpapi/administration_integration_test.go) · [Browser](../../../fe/test/browser/administration.spec.ts) |
| T19 | Expiry and warning boundaries | 06, 09–10 | Pending |
| T20 | Isolated restore including images and configuration | 11 | Pending |

## M01 run record · 2026-12-20

Windows amd64 working tree, before the first commit in the supplied root. Node 22.20.0, npm 10.9.3, Angular runtime 21.2.28, Go 1.26.4, PostgreSQL 18.7, Docker Compose 5.8.1, Playwright 1.65.2 and Microsoft Edge. Ran PostgreSQL on an isolated loopback container with dedicated development and test databases. Temporary secrets and the legacy build stayed in ignored work directories. The Go 1.26.12 download reset, so the verified Go pin uses the locally available Go 1.26.4. Initial database checks used the cached PostgreSQL 18.6 image while 18.7 downloaded.

| Check | Observed result and evidence |
| --- | --- |
| Reference inspection | Read the root and area guides, M01 instructions, Development Plan, Quick Guide, Complete ERD, Fields workbook and V32 spec and frames. Cross-checked the four XLSX sheets against all corresponding JSON rows and all 310 derived placement keys. Confirmed 22 table headers, 190 columns and the 29-FK baseline in the Complete ERD. [Baseline map](M01_BASELINE.md) |
| PostgreSQL startup | `docker compose up -d --wait` reported healthy with the final image. `SHOW server_version` returned 18.7. Reran the Go race and integration suite and the Edge browser smoke on 18.7. The migration command reported zero pending versions and all tests passed. [Compose configuration](../../compose.yaml) |
| Go checks | `gofmt -l cmd internal migrations`, `go mod tidy -diff`, `go mod verify`, `go vet ./...`, `go test -v ./...`, `go build -o ../.work/superpos.exe ./cmd/superpos` passed. Health unit cases covered 200 liveness/readiness, redacted 503, wrong method and draft route absence. [Health tests](../../internal/httpapi/health_test.go) |
| Database tests | `go test -v -count=1 -tags=integration ./...` and `go test -race -count=1 -tags=integration ./...` passed. Clean migration, repeat, rollback of the whole failed migration, forward upgrade and read-back all passed. Real server ping succeeded and a nonexistent database produced a redacted 503. The development CLI reported one migration applied first and zero on repeat. [Integration tests](../../internal/database/migration_integration_test.go) |
| Angular build | `npm.cmd ci`, `npm.cmd run typecheck` and `npm.cmd run build` passed. The first build attempt hit a Windows sandbox directory permission. It passed with workspace path access. [Angular configuration](../../../fe/angular.json) |
| Browser and live health | `curl.exe -fsS http://127.0.0.1:8080/healthz` and `curl.exe -fsS http://127.0.0.1:8080/readyz` both returned `{"status":"ok"}`. `npm.cmd run test:browser` passed in installed Edge with `SUPERPOS_CHROMIUM_PATH` set. Installed Chrome exited at launch before the test. The browser checked actual database readiness through the Angular proxy. [Browser test](../../../fe/test/browser/readiness.spec.ts) |
| Contract generation and tests | `npm.cmd run generate:api -- --check` passed. `npm.cmd test` passed four tests. Synthetic arithmetic observed in the harness matched expected LKR 930.00 sale, LKR 315.00 credit, LKR 615.00 retained, and 15 units worth LKR 1,300.00. The suite verified schema and conflict examples and rejected numeric and over-precision payloads. [Draft](../../contracts/p11.openapi.json) · [Fixtures](../../fixtures/m01/synthetic.json) · [Tests](../../../fe/test/p11.test.mjs) |
| Legacy baseline | Copied and compiled the neighboring legacy source into an isolated environment. The initial legacy migration caused HTTP 500 at login due to schema drift. A Prisma diff applied only to the disposable database enabled the sanitized replay. `node fixtures/m01/replay-legacy.mjs` posted 201, read back `INV-0001` for LKR 630.00, and verified weighted input returned 422. SQL confirmed one invoice, line and movement, and stock fell from 10 to 8. [Replay evidence and limits](M01_BASELINE.md#isolated-legacy-replay) |
| Source-only rehearsal | Repeated Go race and integration tests and rebuilt the executable from `.work/clean-m01`. Ran `npm.cmd ci --offline --no-fund --no-audit`, generated-type drift check, all four Node tests, Angular type check, build and Edge smoke from the copy. All passed using the isolated PostgreSQL service and verified Go API. [Repeatable commands](../../README.md#verification) |
| CI | Added a GitHub Actions workflow for a unified workspace checkout. A remote run remains pending. [Workflow](../../.github/workflows/m01.yml) |

At the end of this run, M01 owner acceptance was pending and T01–T20 were assigned to their respective milestones.

## M01 prerequisite recheck · 2026-12-24

Rechecked the current Windows workspace using Go 1.26.4, Node 22.20.0 and npm 10.9.3. The root repository still has no commit. Read the three repository guides, the phase plan, the progress and decision records, and the relevant Development Plan sections.

| Check | Observed result and evidence |
| --- | --- |
| Go source and build | `gofmt -l cmd internal migrations` and `go mod tidy -diff` had no output. `go mod verify`, `go vet ./...`, `go test -count=1 ./...` and `go build -o ../.work/m01-recheck.exe ./cmd/superpos` passed. [Health tests](../../internal/httpapi/health_test.go) |
| Clean database and migration | `go test -race -v -count=1 -tags=integration ./...` passed on a fresh, temporary PostgreSQL 18.7 container with generated test credentials. Verified clean migration, repeat, rollback after a forced failure, forward upgrade, read-back and redacted readiness failure. The first attempt using the existing local `.env` failed PostgreSQL password authentication. The fresh test container was stopped after the run. [Database tests](../../internal/database/migration_integration_test.go) |
| Angular and contracts | `npm.cmd run generate:api -- --check`, `npm.cmd test` (four tests), `npm.cmd run typecheck` and `npm.cmd run build` passed. The build needed a retry with workspace path access after Windows blocked directory traversal. [Contract tests](../../../fe/test/p11.test.mjs) · [Field reference test](../../../fe/test/references.test.mjs) |
| Live readiness | Both `/healthz` and `/readyz` returned HTTP 200. `npm.cmd run test:browser` passed in Edge against the running local API and Angular proxy. [Browser test](../../../fe/test/browser/readiness.spec.ts) |
| Legacy baseline | Read the retained disposable replay database in a read-only transaction. It held `INV-0001`, subtotal LKR 700.00, discount LKR 70.00, total LKR 630.00, one line for two units and one movement of −2 with stock moving from 10 to 8. SKU `000101` and barcode `0000000000101` were preserved. The prior HTTP 201 and 422 results remain in the recorded replay evidence. [Legacy baseline](M01_BASELINE.md#isolated-legacy-replay) |

## M01 owner acceptance and local database check · 2026-12-24

The owner approved the M01 development baseline. The running Docker PostgreSQL 18.7 instance reported healthy at `127.0.0.1:15432`. Read-only TCP queries authenticated `superpos_app` to `superpos_dev` and `superpos_migrator` to both `superpos_dev` and `superpos_test`. The effective Compose credentials matched the running container. Goose reported baseline migration version 1 applied. The Go API returned HTTP 200 and `{"status":"ok"}` from `/readyz`. [Compose](../../compose.yaml) · [Baseline SQL](../../migrations/00001_baseline.sql)

The continuation on 2026-12-24 resolved the append-only `audit_events` design for local M02 development. T01 requires HTTP 401 on replay of the old cookie, no cached profile after browser Back, and a saved preference that survives sign-in in English, Sinhala and Tamil. [Decisions](M01_DECISIONS.md) · [Phase plan](Herath_SuperPOS_Phases.md#m02--accounts-session-security-and-the-v32-shell)

## Two-repository layout verification · 2026-12-24

The backend now owns the local Docker setup, database migrations, canonical OpenAPI contract, shared fixtures and progress records. The frontend owns the Angular build and generated TypeScript types. In `be`, the relocated PowerShell launcher found the existing PostgreSQL 18.7 volume and reported zero pending migrations. Go formatting, vet, race-enabled PostgreSQL integration tests and build passed. An Angular-only copy passed a locked install, type checking and production build. With both checkouts available, generated contract drift, four Node tests, the local workbook hash check and Edge readiness passed. The two GitHub Actions workflows passed local YAML and shell syntax checks. Remote runs are pending. [Backend setup](../../README.md) · [Frontend setup](../../../fe/README.md)

## M02 run record · 2026-12-24

P01–P02 work in the separate backend and frontend repositories. The run used local changes on top of backend `11a3de9` and frontend `2c02600`. The M01 development baseline was already accepted. Local verification uses temporary PostgreSQL 18.7 databases and synthetic named administrators on Windows. [M01 acceptance](#m01-owner-acceptance-and-local-database-check--2026-12-24)

- Migration 00002 adds the two business identity tables and one technical audit table. Account provisioning and status changes use operator commands. Runtime access to audits is insert-only. The API uses Argon2id, digested opaque sessions, exact-origin checks, rate limits and password reauthentication for contact or credential changes. [Migration](../../migrations/00002_identity.sql) · [Identity contract](../../contracts/identity.openapi.json)
- The Angular app provides sign-in and a protected account view with the V32 Graphite and Pearl themes, English, Sinhala and Tamil, and session-aware navigation. [Account page](../../../fe/src/app/account.html) · [Locale dictionaries](../../../fe/src/app/messages.json)
- Development defaults are an eight-hour absolute session, per-name sign-in limits, a 15-character minimum passphrase, and current-password confirmation for contact changes. All three languages are enabled for M02. The deployment session duration, audit retention and recovery ownership still require production acceptance. [Operator guide](../../README.md#bootstrap-and-administer-accounts)

| Check | Observed result and evidence |
| --- | --- |
| Go and PostgreSQL | `gofmt -l cmd internal migrations`, `go mod tidy -diff`, `go mod verify`, `go vet ./...`, `go test -count=1 ./...`, and the Go executable build passed. `go test -race -v -count=1 -tags=integration ./...` passed on PostgreSQL 18.7. Verified clean migration, repeat, forced rollback, forward upgrade, anonymous and origin denials, expired, revoked, locked and disabled sessions, rate limits, concurrent last-active protection, password rotation, and runtime audit privileges and redaction. [Migration tests](../../internal/database/migration_integration_test.go) · [Identity tests](../../internal/httpapi/identity_integration_test.go) |
| Angular build | A source-only frontend copy passed `npm.cmd ci --prefer-offline --no-fund --no-audit`, `npm.cmd run typecheck` and `npm.cmd run build`. The final workspace passed the type check and production build after the mobile toolbar adjustment. [Angular configuration](../../../fe/angular.json) |
| Contracts and translations | `npm.cmd run generate:api -- --check`, six Node tests with `npm.cmd test`, and the local workbook hash check with `npm.cmd run test:workbook` passed. The P11 contract and fixture checks still pass. [Identity contract and locale tests](../../../fe/test/identity.test.mjs) · [P11 tests](../../../fe/test/p11.test.mjs) |
| Edge browser and visual checks | `npm.cmd run test:browser` passed four tests against the Angular proxy, real Go service and disposable PostgreSQL. T01 covered saved language, draft and focus continuity during language changes, cross-tab logout, Back navigation and revoked-cookie replay in all three languages. The suite also checked readiness, generic login failure, unsafe return URLs, contact reauthentication and password rotation. Verified Graphite and Pearl layouts at 1440×800, 1366×768, 1024×768, 768×1024, 390×844 and 320×640, plus 200% root font size at 320 CSS px. [Browser tests](../../../fe/test/browser/identity.spec.ts) · [Local screenshots](../../../fe/test-results/identity-T01-saves-all-thr-2a75a-nd-protects-Back-navigation/) |

The local M02 exit gate passed. Remote CI, independent production access review, and review of the Sinhala and Tamil copy by fluent speakers remain pending. M03 remains pending.

### Local sign-in asset follow-up

The Angular process on port 4200 predated the M02 asset and proxy configuration. A fresh server returned JavaScript for `/theme.js`. Added the Herath favicon and a regression test for both assets on a direct sign-in visit. Applied migration 00002 to the loopback development database and restarted the local Go and Angular processes. At `http://localhost:4200`, the script and favicon returned HTTP 200 with JavaScript and icon MIME types, and the unauthenticated profile request returned HTTP 401 JSON. Verified that Edge rendered the saved theme with no theme or favicon console errors. The Angular type check, production build and all five browser tests passed. [Asset regression](../../../fe/test/browser/readiness.spec.ts)

### Local administrator seeder

Added an explicit one-time seeder for the empty loopback `superpos_dev` account directory. It reused the identity transaction and Argon2id hashing, accepted the requested development-length password through a hidden prompt, and wrote an audit event. The standard bootstrap and password-change checks still require at least 15 characters. The local seeded account signed in with HTTP 201 and its verification session signed out with HTTP 204. Go vet and the race-enabled PostgreSQL tests passed. [Seeder](../../dev/seed-admin.ps1) · [Target and password checks](../../internal/identity/development_seed_test.go)

### Shared layout decision · 2026-12-24

Use the full-width Account shell for future signed-in pages. The shell uses 16 px side padding on desktop and 12 px below 768 px. Both Graphite and Pearl passed the outer spacing checks at 1,920 px and the existing smaller browser viewports. [Frontend guide](../../../fe/AGENTS.md#shell-and-geometry) · [Shell styles](../../../fe/src/styles.css) · [Browser checks](../../../fe/test/browser/identity.spec.ts)

## M03 run record · 2026-12-24

P03–P04 on Windows with Go 1.26.4, Node 22.20.0, npm 10.9.3, PostgreSQL 18.7, Playwright 1.65.2 and Microsoft Edge 159.0.4402.72. Working trees based on backend `0b9432c` and frontend `297fc78`. Read the root guide from the supplied archive, both current area guides, the shared project guide, the phase plan, the progress register and P03–P04 source sections. Checked the workbook hash before using its mapping. Used disposable PostgreSQL databases with synthetic administrators and suppliers. [Phase](Herath_SuperPOS_Phases.md#m03--field-settings-languages-and-suppliers) · [Workbook mapping](fields-reference.json)

- Migration 00003 seeds one language policy with English as the default, all three languages enabled and all 170 fields on. The runtime role may update switches and policy and may create or update suppliers. The registry uses the workbook hash in its placement version. Updates compare snapshot revisions under a transaction lock and write redacted audit evidence in the same transaction. The four Storage Location child switches retain their saved values while inheriting parent visibility. [Migration](../../migrations/00003_administration.sql) · [Configuration](../../internal/settings/settings.go)
- The supplier directory uses server-side filtering, UUID cursors and full filtered totals. Phone search compares digits while retaining the leading zero and the stored display formatting. Matching company and contact details require explicit duplicate confirmation. Deactivation preserves the supplier UUID, and the shared active lookup and transaction-aware eligibility check exclude inactive suppliers from new purchases. [Catalogue](../../internal/catalogue/suppliers.go) · [OpenAPI](../../contracts/administration.openapi.json)
- The shared V32 shell loads configuration before protected forms. Field and language changes refresh other signed-in tabs. The settings pages support preview, cancel, confirmed reset and conflict comparison. Supplier and Account controls use distinct workbook keys and omit hidden values on ordinary edits. [Settings](../../../fe/src/app/field-settings.html) · [Supplier directory](../../../fe/src/app/suppliers.html) · [Account](../../../fe/src/app/account.html)

| Check | Observed result and evidence |
| --- | --- |
| M02 entry gate | Confirmed the M01 development acceptance and M02's recorded dependencies. Reran the M02 Go race-enabled integration suite and all five Edge tests on fresh PostgreSQL 18.7. T01 passed in all three languages, including revoked-cookie replay and Back navigation. The pre-change Angular type check, build, six Node tests, contract drift check and workbook hash check passed. [M01 acceptance](#m01-owner-acceptance-and-local-database-check--2026-12-24) · [M02 tests](../../../fe/test/browser/identity.spec.ts) |
| Go and migration | `gofmt -l cmd internal migrations docs/superpos/reference.go`, `go mod tidy -diff`, `go mod verify`, `go vet -tags=integration ./...`, `go test -race -count=1 ./...`, and `go build -o ../.work/phase-check.exe ./cmd/superpos` passed. The CLI applied three migrations on a fresh database and zero on repeat. `go test -race -v -count=1 -tags=integration ./...` passed with the M02-to-M03 upgrade, seed replay, read-back, forced rollback, concurrent settings writes, restricted runtime permissions, and supplier eligibility and history. [Migration tests](../../internal/database/migration_integration_test.go) · [Administration tests](../../internal/httpapi/administration_integration_test.go) |
| Angular and contracts | `npm.cmd run generate:api -- --check`, `npm.cmd test` (eight tests), `npm.cmd run test:workbook`, `npm.cmd run typecheck`, and `npm.cmd run build` passed. Checked all three message dictionaries, workbook placement labels and the P11, identity and administration contracts. [Contract tests](../../../fe/test/administration.test.mjs) · [Workbook check](../../../fe/test/workbook-check.mjs) |
| Edge acceptance | `npm.cmd run test:browser` passed all eight tests through the Angular proxy with the Go API and PostgreSQL. T02, T03, T17 and M03's portion of T18 passed their browser scenarios, and T01 passed again. Checked store-default fallback for a disabled saved preference, both V32 themes at 1440×800, 1366×768, 1024×768, 768×1024, 390×844 and 320×640, and settings reflow at 200% text size. The rerun verified the fixes for the 200% overflow and Escape focus restoration. [Browser tests](../../../fe/test/browser/administration.spec.ts) · [Local screenshots](../../../fe/test-results/administration-store-langu-6390a-ens-and-all-three-languages/) |

The M03 local exit gate passed. Independent fluent review of Sinhala and Tamil copy, remote paired CI and owner acceptance remain pending. Receiving and historical-location checks for T02–T03 and rendered coverage for all T18 placements depend on the later workflows specified in the plan.

### Local development startup follow-up

The Angular server at `http://localhost:4200` was proxying to the M02 Go executable on port 8080, and `superpos_dev` was at migration 2. Applied migration 00003 to the loopback development database and restarted the Go API with the M03 build and the matching browser origin. A read-only query confirmed version 3, 170 enabled switches and one store language row. Through the Angular proxy, `/readyz` returned HTTP 200 and the field settings, language settings, supplier list and active lookup returned the expected HTTP 401 for an anonymous request. [Migration](../../migrations/00003_administration.sql)

## M04 run record · 2026-12-24

P05–P07 on Windows, based on backend `cd45c8d` and frontend `8425e5a`. Used Go 1.26.4, Node 22.20.0, npm 10.9.3, PostgreSQL 18.7, Playwright 1.65.2 and Edge 159.0.4402.72. Read the root `AGENTS.md` from the starter archive, both current repository guides, the phase plan, the progress register and the referenced Development Plan sections. Confirmed M01 and M02 were accepted. On the M03 source, reran the Go race-enabled integration suite and all eight Edge tests against disposable PostgreSQL. T01, T02, T03, T17 and T18 passed their applicable prior-phase scenarios. [Entry gate](#m03-run-record--2026-12-24) · [Phase](Herath_SuperPOS_Phases.md#m04--catalogue-product-search-and-pricing)

- Migration 00004 adds categories, brands and the 19-column products table. The API ranks visible exact SKU and barcode matches first, searches all populated product languages, applies filters before totals and pages by rank and UUID. Category and brand reassignment previews bind the source, destination and affected product membership. Product changes and directory writes commit with redacted audit evidence. [Migration](../../migrations/00004_catalogue.sql) · [OpenAPI](../../contracts/catalogue.openapi.json)
- Development uses whole pieces, up to six fractional digits for kg and litres, and one server function for half-up LKR price previews. New products default to inactive with zero available stock. A ledger fixture verified that the first movement locks the base unit. PostgreSQL verified that a failed audit rolled back the catalogue row. [Pricing](../../internal/catalogue/pricing.go) · [API tests](../../internal/httpapi/catalogue_integration_test.go)
- Product images accept JPEG or PNG up to 2 MiB and 2048 pixels per edge. The service re-encodes images as PNG and stores them under a controlled content-derived name. Operators can set `SUPERPOS_PRODUCT_IMAGE_DIR` for persistent storage and include it in database backup rehearsals. [Image storage](../../internal/catalogue/images.go) · [Operator guide](../../README.md#catalogue-and-product-images)
- The V32 catalogue, setup and editor run in the shared Angular shell. They use the workbook field keys, keep hidden values out of edit payloads and render English, Sinhala and Tamil. The first browser run exposed a test expecting the shorter preview label. A second run exposed the shared fixture account's sign-in limit. Matching the actual translated label and provisioning a separate synthetic catalogue administrator fixed those test failures while preserving the production limiter. [Browser scenarios](../../../fe/test/browser/catalogue.spec.ts) · [Paired CI](../../.github/workflows/m01.yml)

| Check | Observed result and evidence |
| --- | --- |
| Go and migration | `gofmt -l cmd internal migrations docs/superpos/reference.go`, `go mod tidy -diff`, `go mod verify`, `go vet -tags=integration ./...`, `go test -race -count=1 ./...` and the Go build passed. `go test -race -v -count=1 -tags=integration ./...` passed. Goose applied four migrations on clean install and zero on repeat. The M03-to-M04 upgrade preserved an existing supplier and a disabled field switch and left the catalogue empty. [Migration tests](../../internal/database/migration_integration_test.go) · [API tests](../../internal/httpapi/catalogue_integration_test.go) |
| Contracts and frontend | `npm.cmd run generate:api -- --check`, `npm.cmd test` (10 tests), `npm.cmd run test:workbook`, `npm.cmd run typecheck` and `npm.cmd run build` passed. The Windows sandbox blocked esbuild from reading parent directories on the initial build. The approved rerun with path access passed. The paired workflow parsed as YAML and all six shell steps passed `bash -n`. [Contract tests](../../../fe/test/catalogue.test.mjs) · [Workflow](../../.github/workflows/m01.yml) |
| Edge acceptance | `npm.cmd run test:browser` passed all 10 tests through the Angular proxy, Go and disposable PostgreSQL. The new scenarios exercised T03 and T04, checked both themes at 1440×800, 1366×768, 1024×768, 768×1024, 390×844 and 320×640, and preserved editor drafts through all three languages. The final rerun verified unbroken LKR amounts, scrolling within the results table, and editor reflow at 200% text size. [Browser tests](../../../fe/test/browser/catalogue.spec.ts) · [Graphite catalogue](../../../fe/test-results/catalogue-T03-and-T04-mana-ad8c4-n-and-edit-a-zero-stock-SKU/catalogue-graphite.png) · [Tamil Pearl editor](../../../fe/test-results/catalogue-catalogue-editor-1aeee--theme-and-viewport-changes/editor-pearl-tamil-320.png) |

The M04 local exit gate passed, and the owner accepted the phase on 2026-12-24. Independent fluent review of Sinhala and Tamil copy, remote paired CI and production accounting and backup approvals remain pending. Historical receipt coverage is due in M05 and as-sold price checks are due in later sales phases. M05 remains pending.

### Local development startup follow-up

The Angular proxy at `http://localhost:4200` reached an M03 Go executable on port 8080. Both direct and proxied requests to categories, brands and products returned HTTP 404, and the loopback `superpos_dev` database was at migration 3. Applied migration 00004 and restarted the Go API with the M04 build and the matching browser origin. The proxy then returned HTTP 200 from `/readyz` and HTTP 401 with no session from all three catalogue routes. A read-only database check confirmed version 4 and runtime access to the three catalogue tables. [Migration](../../migrations/00004_catalogue.sql) · [Catalogue contract](../../contracts/catalogue.openapi.json)

The product editor previously refreshed its billing quote for unrelated form edits and submitted unfinished decimal values. The preview now waits for complete pricing inputs and shows a price-specific loading message. A browser regression reproduces the extra request and verifies incomplete selling prices and offer rates leave the API idle. The 11-test Edge suite passed, followed by a final three-test catalogue rerun and the Angular production build. [Product editor](../../../fe/src/app/product-editor.ts) · [Browser regression](../../../fe/test/browser/catalogue.spec.ts)

### Brand translations · 2026-12-24

The requested extension to P05 adds two optional brand name columns for Sinhala and Tamil in migration 00005. The original name remains required and supplies the default. Brand search matches all three names, and the directory, product displays and brand pickers use the selected display language with the usual store fallback. The existing Brand Name switch governs all three names. The migration preserves existing names and product links. [Migration](../../migrations/00005_brand_translations.sql) · [Catalogue contract](../../contracts/catalogue.openapi.json)

The race-enabled PostgreSQL suite verified the upgrade, translation search, duplicate rejection, clearing one translation and field visibility. All 11 Edge tests passed, including storing and displaying translated brands. Type generation, the 10 Node tests, the workbook check, the Angular type check and the production build passed. Applied migration 00005 to loopback development and restarted Go. The Angular proxy returned HTTP 200 from `/readyz` and served the bundle with both brand fields. [API tests](../../internal/httpapi/catalogue_integration_test.go) · [Browser tests](../../../fe/test/browser/catalogue.spec.ts)

## M05 run record · 2026-12-25

P08 location management and receipt history on Windows, based on backend `a3f7c4b` and frontend `4439190`. Read the root `AGENTS.md` in the supplied archive, the current backend and frontend guides, the shared project guide, the phase plan, this register, the decision register and the relevant Development Plan sections. Checked the workbook hash for the field mapping. Used synthetic records and disposable PostgreSQL 18.7. [Phase](Herath_SuperPOS_Phases.md#m05--locations-receipts-and-batch-posting) · [Workbook mapping](fields-reference.json)

- Rechecked M04 from clean checkouts. M01 and M02 were accepted, M03 was verified and M04 was accepted. The fresh M04 database applied five migrations and zero on repeat. The Go race-enabled PostgreSQL suite and all 11 M04 Edge tests passed, including T01, T02, T03, T04, T17 and the applicable T18 scenarios. [M04 run record](#m04-run-record--2026-12-24)
- Migration 00006 adds the five stock tables and seeds one permanent active location named Main Store. It enforces normalized unique location names, the occupied-location guard, supplier invoice uniqueness when present, batch and product agreement, unique balance buckets and movement arithmetic. It seeds no stock. The runtime may manage locations and read existing receipt facts. Location writes compare the stored row revision under lock and append a redacted audit entry. [Migration](../../migrations/00006_receiving.sql) · [Contract](../../contracts/receiving.openapi.json)
- The shared Angular shell provides location management and a receipt detail route by ID. Location names share one stored value across English, Sinhala and Tamil. The Storage Location switch controls the directory and masks receipt location details. [Location page](../../../fe/src/app/stock-locations.html) · [Receipt detail](../../../fe/src/app/stock-receipt.html)

| Check | Observed result and evidence |
| --- | --- |
| Go | Formatting, `go mod tidy -diff`, `go mod verify`, `go vet -tags=integration ./...`, `go test -race -count=1 ./...` and the executable build passed. [Go integration tests](../../internal/httpapi/inventory_integration_test.go) |
| PostgreSQL | Goose applied six migrations on clean install and zero on repeat. `go test -race -v -count=1 -tags=integration ./...` passed on the final migration. Checks covered the M04 upgrade, default permanence, stale location revisions, occupied deactivation, active lookup and pagination, redacted audits, and historical supplier and location reads through the runtime role. The runtime's attempt to insert a receipt was denied. [Migration tests](../../internal/database/migration_integration_test.go) · [Location and receipt tests](../../internal/httpapi/inventory_integration_test.go) |
| Contracts and frontend | `npm.cmd run generate:api -- --check`, `npm.cmd test` (12 tests), `npm.cmd run test:workbook`, `npm.cmd run typecheck` and `npm.cmd run build` passed. [Contract and locale tests](../../../fe/test/receiving.test.mjs) |
| Edge | All 12 tests passed through the Angular proxy, Go and PostgreSQL. The first run sent a direct location visit to Account after sign-in. Adding the stock paths to the safe return list fixed that redirect. The location test retained one name through all three display languages and exercised creation, search, deactivation and visibility restoration. Both themes passed at 1440×800, 1366×768, 1024×768, 768×1024, 390×844 and 320×640. A visual review found cramped Tamil table columns at 320 px. The final rerun verified that the table scrolls within its region and that Pearl reflows at 200% text size and 320 CSS px. [Browser tests](../../../fe/test/browser/stock-locations.spec.ts) · [Graphite screenshot](../../../fe/test-results/m05-final/stock-locations-stock-loca-838d0-across-languages-and-themes/locations-graphite-ta-320.png) · [Pearl screenshot](../../../fe/test-results/m05-final/stock-locations-stock-loca-838d0-across-languages-and-themes/locations-pearl-ta-320.png) |

### Receipt posting completion · 2026-12-25

The owner approved `command_receipts` for M05 development. Migration 00007 enables atomic, replay-safe receipt posting and exposes saleable quantity and nearest eligible expiry to the catalogue. The receiving page supports multiple batches and verified openings. The product editor links to receiving with the saved SKU preselected. The browser saves an uncertain request for the signed-in administrator in the current tab so a reload can retry it. [Replay decision](M01_DECISIONS.md#m05-replay-decision--2026-12-25) · [Migration](../../migrations/00007_receipt_posting.sql) · [Receiving form](../../../fe/src/app/receive-stock.html)

The PostgreSQL 18.7 integration suite passed with the race detector. Clean install applied seven migrations, repeat applied zero, and the upgrade preserved earlier catalogue records. The first integration run exposed an incorrect catalogue scan order. The passing rerun verified the fix. T02, T03, T05 and T13 covered key conflicts, a replay attempted by a different administrator, two identical concurrent submissions, and rollback before balance insertion and after the first movement. [Receipt posting tests](../../internal/httpapi/receipt_posting_integration_test.go)

| Check | Observed result and evidence |
| --- | --- |
| Go | `gofmt -l`, `go mod tidy -diff`, `go mod verify`, `go vet -tags=integration ./...`, `go test -race -count=1 ./...`, the executable build, and `go test -race -v -count=1 -tags=integration ./...` passed. [Migration lifecycle](../../internal/database/migration_integration_test.go) |
| Angular | `npm.cmd run generate:api -- --check`, all 12 Node tests, the workbook checksum, Angular type checking and the production build passed. [Contract and locale tests](../../../fe/test/receiving.test.mjs) |
| Edge | All 13 tests passed through Angular, Go and PostgreSQL. The browser opened receiving from a saved product, preserved two batch rows through all three languages, and submitted both. The test discarded the first response after the server committed, reloaded the page, and confirmed that the original key and payload returned the same receipt with 15 units available. The final focused rerun captured both themes at 320 px. [Receiving browser test](../../../fe/test/browser/receiving.spec.ts) · [Graphite screenshot](../../../fe/test-results/m05-receiving-visual/receiving-product-handoff--cc70a-ceipt-response-after-reload/receive-graphite-ta-320.png) · [Pearl screenshot](../../../fe/test-results/m05-receiving-visual/receiving-product-handoff--cc70a-ceipt-response-after-reload/receive-pearl-ta-320.png) |

Production receiving and import policy decisions and independent fluent review of Sinhala and Tamil remain open.

### Local sign-in follow-up · 2026-12-25

The API on port 8080 expected the numeric loopback origin and rejected sign-in requests from the Angular page at `http://localhost:4200`. The development launcher now defaults to the localhost origin. Applied migration 00007 to the existing loopback `superpos_dev` database and restarted the API. The localhost proxy returned HTTP 200 for the sign-in page and readiness. A sign-in probe with invalid credentials reached credential validation, and an unrelated origin remained forbidden. [Backend launcher](../../start-backend.ps1)

### Storage location translations · 2026-12-25

Migration 00008 preserves existing names as English, adds Sinhala and Tamil names and keeps the same location IDs. Administrators can enter all three names while the interface is in English. The directory, receiving picker and receipt detail use the selected translation when available. Integration tests covered the upgrade, translation search and field visibility. All 13 Edge tests, the Go suites, the frontend contract checks and the Angular build passed. Applied migration 00008 to the loopback development database and restarted the API. The localhost page and readiness probe returned HTTP 200. [Decision](M01_DECISIONS.md#storage-location-translations--2026-12-25) · [Browser test](../../../fe/test/browser/stock-locations.spec.ts)

### Receiving layout and validation follow-up · 2026-12-25

The receiving form places receipt details above batch cards and groups product, quantity and unit cost on one row when space allows. Validation displays the reason at the affected field and focuses the matching batch input. The supplier's printed bill date can be later than physical arrival. Actual arrival still needs to be now or earlier in Colombo, and the existing expiry policy still applies.

The race-enabled PostgreSQL suite verified storage of a later bill date and rejection of invalid calendar dates. All 13 Edge tests passed. The receiving regression checked the first batch at 1045 × 611, mobile layouts, draft preservation, client-side arrival and expiry errors, a server error on the second batch and the original lost-response recovery. Contract generation, the Node tests, workbook check, type checking and the Angular build passed. Restarted the localhost API and verified that the updated bundle is served. [Receipt tests](../../internal/httpapi/receipt_posting_integration_test.go) · [Edge test](../../../fe/test/browser/receiving.spec.ts) · [Receiving screenshot](../../../fe/test-results/receiving-usability/receiving-product-handoff--cc70a-ceipt-response-after-reload/receive-english-1045.png)

### Receipt history directory · 2026-12-25

The signed-in sidebar opens Receipt history at `/inventory/receipts`. The page lists posted deliveries and opening stock in descending Colombo arrival order. It supports searching by receipt ID, visible supplier name or visible invoice number, and opens each receipt's batch details. Migration 00009 adds the history sort index and preserves existing receipt records.

The race-enabled PostgreSQL suite verified migration from version 8, stable pagination across equal arrival times, opening receipts, authentication, and field masking in results and search. All 13 Edge tests passed, with receipt search and drill-down exercised in the receiving test. The frontend contract and locale tests, workbook check, type checking and Angular production build passed. Applied migration 00009 to the loopback development database and restarted the API. Both existing receipts remained in the database and the history page responded at localhost. [History API tests](../../internal/httpapi/inventory_integration_test.go) · [Edge test](../../../fe/test/browser/receiving.spec.ts)

### M05 owner acceptance · 2026-12-25

The owner confirmed M05 complete after verification of storage locations, atomic batch posting and searchable receipt history. The final Edge rerun passed all 13 tests, including sign-in from a direct Receipt history link, exact quantity and cost display, and product details that fit without scrolling at 1440 × 800 and 1045 × 611. Angular type checking and the production build passed. M06 remains pending. [Receipt browser test](../../../fe/test/browser/receiving.spec.ts) · [Catalogue browser test](../../../fe/test/browser/catalogue.spec.ts)

## Run record template

- Milestone, date, commit, environment and responsible person
- Changed behavior, paths, contracts and migrations
- Commands, inputs, expected values, actual values and exit codes
- Failure cases, screenshots, logs and reconciliation evidence
- Missing verification, owner decisions and independent review
- Gate status, reason and next safe task

## Decision record template

| Date | Decision and alternatives | Impacted paths and tests | Migration impact | Owner and status |
| --- | --- | --- | --- | --- |
| — | — | — | — | Pending |
