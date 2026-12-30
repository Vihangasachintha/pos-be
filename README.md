# Herath SuperPOS Backend

This repository owns the Go API, PostgreSQL migrations, Docker development setup and versioned API contracts. The Angular app lives in the separate frontend repository.

## Prerequisites

- Git and Docker Desktop with Linux containers and Docker Compose v2 or later.
- Go 1.26.4. An older Go launcher with automatic toolchain downloads can select it using `go.mod`.

## Start locally on Windows

Run from the backend repository (`pos\be`) with Docker Desktop running.

```powershell
.\start-backend.ps1
```

The script creates `.env` if needed, starts PostgreSQL, applies pending migrations and runs the Go API. In Docker Desktop, the database appears under **Containers → herath-superpos-dev → db-1**. PostgreSQL defaults to `127.0.0.1:15432`. To change the host port, set `SUPERPOS_DB_PORT` in `.env` and rerun the script. Compose reuses the existing database volume when it changes the published port.

`curl.exe -fsS http://127.0.0.1:8080/healthz` checks Go liveness. `curl.exe -fsS http://127.0.0.1:8080/readyz` checks database connectivity and returns HTTP 503 if it fails. Stop the API with Ctrl+C. Run `docker compose down` from `be` to stop the database while retaining its local volume.

## Bootstrap and administer accounts

From `be`, use the local helper with the development database. The helper prompts for the password with input hidden.

```powershell
.\start-backend.ps1 -AdminCommand bootstrap -Username example.admin -FullName 'Example Administrator'
.\start-backend.ps1 -AdminCommand admin-add -Username example.second -FullName 'Example Second Administrator'
.\start-backend.ps1 -AdminCommand admin-status -Username example.second -Status locked
```

Bootstrap works once on an empty account directory. Additional accounts are named and initially active. Status may be `active`, `locked` or `disabled`. Locking or disabling an account revokes its sessions, and the last active administrator cannot be locked or disabled through the maintenance command. Reactivate an account with `-Status active`.

For the local development account, run `.\dev\seed-admin.ps1` from `be` and enter the password at the hidden prompt. The seeder creates username `pos` with profile email `pos@gmail.com` on an empty loopback `superpos_dev` database. It accepts a development password of 12–256 characters. Sign in with the username `pos`.

For controlled maintenance on an authorized service host, set `SUPERPOS_MIGRATION_URL` through the secret manager and call the same binary commands directly. Supply a passphrase of 15–256 characters as one UTF-8 line on standard input for `bootstrap USERNAME FULL_NAME` and `admin-add USERNAME FULL_NAME`. `admin-status USERNAME STATUS` requires no password input. Use an approved secret input mechanism for automated provisioning.

The local helper configures the browser origin as `http://localhost:4200`. To use another loopback browser origin, set `SUPERPOS_APP_ORIGIN` to that exact URL and set `SUPERPOS_ALLOW_LOCAL_HTTP=1` before starting the backend. Direct `serve` requires `SUPERPOS_APP_ORIGIN`. Set it to the exact HTTPS application origin in deployed environments, for example `https://pos.example.invalid`. Terminate TLS at a trusted reverse proxy, route `/api/` to Go and keep the Go listener and PostgreSQL private. The local HTTP option requires a loopback Go listener. `SUPERPOS_SESSION_TTL` defaults to `8h` and accepts durations from `1m` through `24h`.

Apply migrations as the database owner with the existing `superpos_app` runtime role provisioned. The runtime role may append audit evidence. Read audits through a separate restricted operator connection. The deployed session lifetime, audit retention and recovery ownership require production acceptance.

## Field settings and suppliers

Migration 00003 creates the singleton store language policy, seeds all 170 switches from the verified workbook mapping, and creates the supplier directory. English is the default and all three languages and all field switches start enabled. The field seed inserts missing keys and preserves existing choices. Use a later migration when adding or revising registry entries.

The [administration contract](contracts/administration.openapi.json) defines protected field and language reads and updates, the supplier directory and the active-only `GET /api/v1/suppliers/lookup` endpoint. Settings changes require the last revision and commit with an audit entry. A stale revision returns HTTP 409. Supplier edits use the record's revision, and an empty string clears a visible optional value. Optional phone values are text. Search strips formatting for the phone match and retains leading zeros. A matching company and contact returns a warning that the administrator can explicitly confirm.

Deactivate a supplier to remove it from new purchase choices while keeping its directory record. The catalogue service provides a row-locked eligibility check for the future receipt transaction. Use the stored supplier UUID for historical references.

## Catalogue and product images

Apply the current migrations before serving the API. The [catalogue contract](contracts/catalogue.openapi.json) defines category and brand directories, a reassignment preview, product search and editing, server price previews and protected image reads. Category and brand deletion returns HTTP 409 while products reference the entry. Preview reassignment again after a classification or affected membership changes.

Brands keep their required default name and can have optional Sinhala and Tamil names. Directory search matches all three names. The existing Brand Name field switch controls all three. An empty string clears an optional translation.

Product codes are text. Products start with zero available stock and have no expiry until inventory records exist. Catalogue edits use the current revision and accept Piece, Kilogram or Litre. Minimum stock accepts whole pieces or up to six decimal places for kg and litres. The LKR billing preview applies the offer to the list price and rounds half-up to cents. The first stock movement freezes the base unit. Future ledger writers must lock the product row before validating its unit and inserting movements.

Set `SUPERPOS_PRODUCT_IMAGE_DIR` to a persistent service-owned, backed-up directory. The local default is `.data/product-images` relative to the Go working directory. The API accepts JPEG and PNG up to 2 MiB and 2048 pixels per side, re-encodes them to PNG and serves the current image through the authenticated product route. If a reverse proxy caps body size, allow 3 MiB for catalogue JSON uploads. Include the image directory with the PostgreSQL backup and restore both to the same target instance. Retain replaced files for the lifetime of database backups that can reference them. For a consistent backup, take the image copy after the database snapshot while the image store is append-only.

## Stock locations and receipt history

Migration 00006 adds the five stock tables and seeds the permanent **Main Store** location without adding any stock. Manage locations at `/inventory/locations`. Migration 00008 preserves existing names as English and adds Sinhala and Tamil names on the same location record. A location needs at least one name. A save compares the last observed record revision and returns a conflict if the location changed. Locations holding stock and the permanent default must stay active. The Storage Location switch hides the directory and masks location details on receipt reads.

Migration 00007 adds durable command results and enables receipt posting. Use **Receive stock** or open a saved product and choose **Receive stock** to preselect it. For a supplier delivery, choose its actual supplier and enter the bill reference and date when available. The bill date comes from the supplier's invoice and may be later than arrival. Enter the actual arrival date and time in Colombo. Each batch has an exact decimal quantity and cost. Expiry dates on or before today in Colombo are rejected. If Storage Location is off, new batches use Main Store.

Use **Opening stock** for a verified count before a SKU has stock movements. Enter the supporting count reference and record each batch and condition separately. Approval of a live import and its cutoff follows the evidence and reconciliation process in the decision record. [Decision record](docs/superpos/M01_DECISIONS.md)

Open **Receipt history** at `/inventory/receipts` to see posted supplier deliveries and opening stock, ordered by arrival time with the newest first. Search by receipt ID, visible supplier name or visible supplier invoice number. Select a receipt ID to view its batches. Migration 00009 indexes the history order on existing receipt records.

The [receiving contract](contracts/receiving.openapi.json) defines location operations, receipt posting, receipt history and receipt details. Supply a UUID in `Idempotency-Key` for each new receipt. Retrying the same submission with the same administrator and key returns the original receipt ID. If the browser loses the response, use **Retry receipt** to confirm the committed result with the saved request. PostgreSQL commits the receipt, batches, balances, movements, audit and command result together.

## Sales and collections API

The loopback HTTP launcher applies pending migrations and enables the [P11 sales routes](contracts/p11.openapi.json) and sales history by default. Set `SUPERPOS_ENABLE_DEVELOPMENT_SALES=0` to turn them off in the launcher, or set it to `1` when running the Go executable directly for loopback development. The executable requires a loopback HTTP listener and origin for this mode. The development policy uses no taxes or fees. Production rollout requires approval of invoice numbering, discount eligibility, taxes, fees, caller identity and settlement evidence. [Decision record](docs/superpos/M01_DECISIONS.md)

- `POST /api/v1/sales` takes a current quote, product IDs, exact quantities and any payment legs. Supply an optional customer UUID for a named sale, or use null for a walk-in. The server locks catalogue prices, applies the offer and allocated discounts once, and issues eligible stock by earliest expiry. It saves the invoice, batch-specific line snapshots, payment facts and stock movements in one transaction. It returns HTTP 409 `PRICE_CHANGED` when the quote needs refresh and confirmation.
- `POST /api/v1/sales/{id}/payments` records applied amounts against the locked invoice. Use cash amounts after change. For noncash, verify the result in the originating channel and send its provider-qualified reference, for example `example:000042`. Use `payment_leg_status: pending` for an unresolved leg. Its reservation leaves the outstanding total unchanged. Resolve the same method, reference and amount with `confirmed` or `failed` and a fresh key. A confirmed payment that cannot be matched to a local invoice requires reconciliation with the originating channel and its original reference.
- Every write uses an administrator session, the application Origin and a UUID `Idempotency-Key` distinct from `X-Request-ID`. Retry an uncertain result with the original key and payload. HTTP 200 returns the original committed receipt, including its original outstanding amount. HTTP 201 confirms the first commit. A changed request or different administrator using the same key for that operation receives HTTP 409. A rejected request may be retried with the same key and body after its underlying failure is resolved.
- To exercise `POST /api/sales` locally, set `SUPERPOS_LEGACY_SALE_PRODUCT_IDS` to a JSON map from positive numeric old IDs to their reviewed product UUIDs. The route accepts the legacy whole-unit payload and returns the legacy invoice and item shapes with numeric IDs. The integration must use the current administrator session and a stable idempotency key. Legacy card and bank-transfer submissions also require `payment_reference`. The original caller must adopt those requirements before cutover.

## Sales history and refunds

Apply migration 00012 before starting the sales-enabled development API. Open **Sales history** in the signed-in Angular sidebar. The history and invoice pages use the [sales history contract](contracts/sales-history.openapi.json), and later collections use the P11 payment operation. Refund preview quotes the available credit from the invoice and its remaining entitlement. A refund group reserves all its legs in one transaction. Record an unresolved external leg as pending and resolve it after checking the originating channel. [Operator workflow](docs/superpos/M08_SALES_HISTORY.md)

## Expenses and alerts

Apply migration 00013 before using **Expenses** and **Notifications**. Start the development alert worker separately with `./start-backend.ps1 -Worker` after reconciling opening data. On a managed host, run `superpos worker` with the runtime database connection. [Operator and worker guide](docs/superpos/M09_EXPENSES_ALERTS.md)

## Dashboard

Open **Dashboard** in the signed-in sidebar. The report uses the current Asia/Colombo business day and committed records. Card links open the matching filtered list. Sales history is available for read-only review when the server runs with sales commands disabled. [Dashboard operator and administrator guide](docs/superpos/M10_DASHBOARD.md)

## Verification

From `be`, prepare PostgreSQL and set the test database URL in the current PowerShell session before running the backend checks.

```powershell
.\start-backend.ps1 -MigrateOnly
gofmt -l cmd internal migrations docs/superpos/reference.go
go mod tidy -diff
go mod verify
go vet ./...
go test ./...
go test -v -count=1 -tags=integration ./...
go build -o bin/superpos.exe ./cmd/superpos
```

The integration tests create disposable schemas in `superpos_test` and use temporary image storage. They exercise clean install, repeat, rollback, forward upgrades and the workflows through M10 using the restricted runtime role. Use the Compose-created test database and migrator account for these checks. Run `go test -race -count=1 -tags=integration ./...` for the concurrency suite.

## Integration with the frontend

Check out the frontend as a sibling named `fe` to run the contract and browser checks. The backend owns `contracts/` and `fixtures/`. The frontend generates its TypeScript types from the backend contract and keeps the generated output in its own repository.

The [backend CI workflow](.github/workflows/m01.yml) runs Go checks and PostgreSQL integration tests on pushes and pull requests. To run the paired contract and browser checks in GitHub Actions, set `SUPERPOS_FRONTEND_REPOSITORY` to the frontend's `owner/repo` path in the backend repository variables. Give the workflow read access through `SUPERPOS_FRONTEND_READ_TOKEN` for a private frontend. Run the workflow manually with a full frontend commit SHA to check the exact pair of revisions.

For hosting, build and run the Go API independently from the Angular static bundle. Configure the web host to route API requests to the Go service over the chosen HTTPS origin. Keep PostgreSQL private to the API and run migrations with separate credentials. SaaS tenant isolation belongs to a later design decision.

See the [progress register](docs/superpos/PROGRESS.md), [baseline and mapping](docs/superpos/M01_BASELINE.md), and [decision record](docs/superpos/M01_DECISIONS.md).

For release verification, load, isolated backup and point-in-time recovery, and staff acceptance, use the [M11 runbook](docs/superpos/M11_RELEASE.md).
