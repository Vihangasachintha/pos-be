# Herath SuperPOS | Progress and evidence

This register records observed verification and outstanding acceptance. Keep the original plan unchanged. Use pending, in progress, blocked, verified or accepted. Attach a path to every claim and keep sensitive data out of this file.

| Phase | Scope | Status | Evidence and outstanding decision |
| --- | --- | --- | --- |
| M01 | Baseline and contracts | Accepted | Owner accepted the documented development baseline on 2026-12-24. [Verification](#m01-prerequisite-recheck--2026-12-24) · [Decision record](M01_DECISIONS.md) |
| M02 | Accounts, session security and the V32 shell | Blocked | The audit design decision is pending under the [M02 entry conditions](Herath_SuperPOS_Phases.md#m02--accounts-session-security-and-the-v32-shell). |
| M03 | Field settings, languages and suppliers | Pending | — |
| M04 | Catalogue, product search and pricing | Pending | — |
| M05 | Locations, receipts and batch posting | Pending | — |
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
| T01 | Session revocation and language | 02 | Pending. The current M01 API returns 404 for `GET /api/v1/me`. The acceptance case requires 401 for a revoked session and a cleared profile in each browser language. [M02 exit conditions](Herath_SuperPOS_Phases.md#m02--accounts-session-security-and-the-v32-shell) |
| T02 | Storage Location round trip | 03, 05, 10 | Pending |
| T03 | Supplier history and classification | 03–05 | Pending |
| T04 | Leading-zero barcode and immutable sale price | 04, 06, 08 | Pending |
| T05 | Receipt replay and value | 05–06 | Pending |
| T06 | Damage, disposal and stale count | 06 | Pending |
| T07 | Final-unit race and lost response | 07 | Pending |
| T08 | Split-payment search and totals | 07–08, 10 | Pending |
| T09 | Partial credit and replay | 08, 10 | Pending |
| T10 | Expense reminder resolution | 09–10 | Pending |
| T11 | Worker restart at expiry | 09–10 | Pending |
| T12 | Dashboard drill-downs and empty period | 10 | Pending |
| T13 | Receipt rollback | 05 | Pending |
| T14 | Same key with different payload | 07 | Pending |
| T15 | Interrupted split refund | 08 | Pending |
| T16 | Concurrent final-unit credit | 08 | Pending |
| T17 | Stale settings revision | 03 | Pending |
| T18 | All switches and placements | 03, 10 | Pending |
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

Gate requires the owner to accept the scope, legacy source and decisions in the register. The next implementation task, once authorized, is the T01 revoked-session failure case and the approved audit design. The T01–T20 results above remain pending for their assigned workflow milestones.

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

M02 awaits a decision on the proposed append-only `audit_events` table. T01 will need to show that a replay of the old session receives HTTP 401, that Back exposes no cached profile, and that the saved preference survives a new sign-in in English, Sinhala and Tamil. [Decisions](M01_DECISIONS.md) · [Phase plan](Herath_SuperPOS_Phases.md#m02--accounts-session-security-and-the-v32-shell)

## Two-repository layout verification · 2026-12-24

The backend now owns the local Docker setup, database migrations, canonical OpenAPI contract, shared fixtures and progress records. The frontend owns the Angular build and generated TypeScript types. In `be`, the relocated PowerShell launcher found the existing PostgreSQL 18.7 volume and reported zero pending migrations. Go formatting, vet, race-enabled PostgreSQL integration tests and build passed. An Angular-only copy passed a locked install, type checking and production build. With both checkouts available, generated contract drift, four Node tests, the local workbook hash check and Edge readiness passed. The two GitHub Actions workflows passed local YAML and shell syntax checks. Remote runs are pending. [Backend setup](../../README.md) · [Frontend setup](../../../fe/README.md)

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
