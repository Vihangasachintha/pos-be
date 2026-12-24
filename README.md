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

The local helper configures the browser origin as `http://127.0.0.1:4200`. Direct `serve` requires `SUPERPOS_APP_ORIGIN`. Set it to the exact HTTPS application origin in deployed environments, for example `https://pos.example.invalid`. Terminate TLS at a trusted reverse proxy, route `/api/` to Go and keep the Go listener and PostgreSQL private. For local development only, `SUPERPOS_ALLOW_LOCAL_HTTP=1` permits a loopback HTTP origin and requires a loopback Go listener. `SUPERPOS_SESSION_TTL` defaults to `8h` and accepts durations from `1m` through `24h`.

Apply migrations as the database owner with the existing `superpos_app` runtime role provisioned. The runtime role may append audit evidence. Read audits through a separate restricted operator connection. The deployed session lifetime, audit retention and recovery ownership require production acceptance.

## Field settings and suppliers

Migration 00003 creates the singleton store language policy, seeds all 170 switches from the verified workbook mapping, and creates the supplier directory. English is the default and all three languages and all field switches start enabled. The field seed inserts missing keys and preserves existing choices. Use a later migration when adding or revising registry entries.

The [administration contract](contracts/administration.openapi.json) defines protected field and language reads and updates, the supplier directory and the active-only `GET /api/v1/suppliers/lookup` endpoint. Settings changes require the last revision and commit with an audit entry. A stale revision returns HTTP 409. Supplier edits use the record's revision, and an empty string clears a visible optional value. Optional phone values are text. Search strips formatting for the phone match and retains leading zeros. A matching company and contact returns a warning that the administrator can explicitly confirm.

Deactivate a supplier to remove it from new purchase choices while keeping its directory record. The catalogue service provides a row-locked eligibility check for the future receipt transaction. Use the stored supplier UUID for historical references.

## Catalogue and product images

Apply migrations through 00005 before serving the catalogue. The [catalogue contract](contracts/catalogue.openapi.json) defines category and brand directories, a reassignment preview, product search and editing, server price previews and protected image reads. Category and brand deletion returns HTTP 409 while products reference the entry. Preview reassignment again after a classification or affected membership changes.

Brands keep their required default name and can have optional Sinhala and Tamil names. Directory search matches all three names. The existing Brand Name field switch controls all three. An empty string clears an optional translation.

Product codes are text. Products start with zero available stock and have no expiry until inventory records exist. Catalogue edits use the current revision and accept Piece, Kilogram or Litre. Minimum stock accepts whole pieces or up to six decimal places for kg and litres. The LKR billing preview applies the offer to the list price and rounds half-up to cents. The first stock movement freezes the base unit. Future ledger writers must lock the product row before validating its unit and inserting movements.

Set `SUPERPOS_PRODUCT_IMAGE_DIR` to a persistent service-owned, backed-up directory. The local default is `.data/product-images` relative to the Go working directory. The API accepts JPEG and PNG up to 2 MiB and 2048 pixels per side, re-encodes them to PNG and serves the current image through the authenticated product route. If a reverse proxy caps body size, allow 3 MiB for catalogue JSON uploads. Include the image directory with the PostgreSQL backup and restore both to the same target instance. Retain replaced files for the lifetime of database backups that can reference them. For a consistent backup, take the image copy after the database snapshot while the image store is append-only.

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

The integration tests create disposable schemas in `superpos_test` and use temporary image storage. They exercise clean install, repeat, rollback, forward upgrades, and the identity, administration and catalogue APIs using the restricted runtime role. Use the Compose-created test database and migrator account for these checks. Run `go test -race -count=1 -tags=integration ./...` for the concurrency suite. The scheduled alert entry point belongs to M09.

## Integration with the frontend

Check out the frontend as a sibling named `fe` to run the contract and browser checks. The backend owns `contracts/` and `fixtures/`. The frontend generates its TypeScript types from the backend contract and keeps the generated output in its own repository.

The [backend CI workflow](.github/workflows/m01.yml) runs Go checks and PostgreSQL integration tests on pushes and pull requests. To run the paired contract and browser checks in GitHub Actions, set `SUPERPOS_FRONTEND_REPOSITORY` to the frontend's `owner/repo` path in the backend repository variables. Give the workflow read access through `SUPERPOS_FRONTEND_READ_TOKEN` for a private frontend. Run the workflow manually with a full frontend commit SHA to check the exact pair of revisions.

For hosting, build and run the Go API independently from the Angular static bundle. Configure the web host to route API requests to the Go service over the chosen HTTPS origin. Keep PostgreSQL private to the API and run migrations with separate credentials. SaaS tenant isolation belongs to a later design decision.

See the [progress register](docs/superpos/PROGRESS.md), [baseline and mapping](docs/superpos/M01_BASELINE.md), and [decision record](docs/superpos/M01_DECISIONS.md).
