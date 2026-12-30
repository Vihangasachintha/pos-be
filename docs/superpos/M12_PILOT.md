# M12 supervised pilot and handover

Use this runbook for a single store. Keep synthetic rehearsal records and actual store records in separate evidence locations. The pilot starts after the store owner and a named operator authorize the window and write freeze, and the technical lead clears the release prerequisites. Record Colombo timestamps with the offset.

## Release and entry record

The local rehearsal uses owner-accepted candidate `m11-local-candidate-3-2026-12-29`, schema 13, Go 1.26.4, Node 22.20.0 and PostgreSQL 18.7. Its [manifest](../../../.work/m11-candidate-final/manifest.json) identifies the two source bases, build files and dependency inventories. The final M11 source commits are backend `7e23d10` and frontend `3c6bd29`. The candidate contains the M11 posting and reporting optimizations, alert heartbeat and keyboard skip navigation. The recovery drill used compatible prior binary SHA-256 `bd28f35b14f4a3d8f516dd0331ad95546a0dbbbb20cf3d28d31d8d33b2d62ef9`.

| Artifact | SHA-256 |
| --- | --- |
| Candidate manifest | `bc4fb8531877f30c23693795082f9f4bc097cf62579738dc2f4c0e5e84e1aebd` |
| Candidate Go binary | `fe9e7bbcbb5e50af07543fc56bace80c4a7f73270f46ba80a30cf94f3b150d92` |

Verify the manifest digest from the accepted record and every listed file's byte count and SHA-256 before starting the package. On Windows, use `Get-FileHash -LiteralPath <file> -Algorithm SHA256`. The release owner records the immutable artifact location, paired source revisions or release tags, configuration version, package checksums and compatible fallback package. If fixing a release blocker changes the code or build, requalify the new candidate and obtain explicit acceptance of its digest before scheduling cutover.

The packaged sales writer is limited to loopback HTTP with development pricing assumptions. Checkout and settlement also depend on the active caller and the approved product crosswalk. Live trading is blocked until the owner and accounting approve the pricing, tax, charges and settlement rules, the integration owner verifies the actual caller, and a candidate supports posting on the approved HTTPS origin. See the [decision register](M01_DECISIONS.md) and the [P11 contract](../../contracts/p11.openapi.json).

| Entry evidence to attach | Accountable role | Actual evidence or decision |
| --- | --- | --- |
| Staff training, independent access/money/stock/migration review, and fluent Sinhala and Tamil review | Store admin and named reviewers | Open |
| Approved target host, PostgreSQL major and authorized sanitized clone, sanitized upgrade with zero unexplained differences, target-LAN capacity test and paired CI on exact source revisions | Technical lead | Open |
| Independent encrypted backup and WAL storage, image/configuration inventory, alternate key custodian, isolation and restore rehearsal with measured downtime and recovery | Operator and technical lead | Open |
| Validated production policies, reviewed checkout integration and accepted HTTPS-capable package | Store owner, accounting and integration owner | Open |
| Named primary and alternate, live window, maximum freeze duration, authorized pilot stock, manual fallback, and permission to freeze and reopen writes | Store owner and operator | Open |

## Cutover checklist

1. **Before the freeze.** Walk through [receiving and stock](M06_STOCK_CONTROLS.md), [invoice lookup and refunds](M08_SALES_HISTORY.md), [expenses and inbox](M09_EXPENSES_ALERTS.md), and [Dashboard and settings](M10_DASHBOARD.md). Confirm a manual fallback for interruptions, including who records which accepted requests and who verifies unresolved payment or refund references with the originating channel. Close in-flight receipts. Reconcile pending or indeterminate outcomes using original keys and verified settlement evidence. Record the fallback package and maximum permitted downtime.
2. **Freeze and capture.** Block writes from all application and checkout entry points and stop the old scheduler. Verify the state from the service inventory and the approved client paths. Record the cutoff, active service instances, schema, prior build/configuration identifiers and last accepted command. Capture a consistent final database backup, WAL through the cutoff and the matching immutable image inventory. Record storage IDs, checksums, backup time and who verified access from an isolated target. Keep write access frozen if recovery media cannot be verified.
3. **Upgrade and stage.** Use the separate migration role. Apply the reviewed numbered migrations in sequence, record duration and repeat until zero changes are pending. Schema 13 already present means the M11 candidate applies zero. Import the approved remaining delta using the source-to-target crosswalk and cutoff. For each SKU, record either full ledger replay or a verified opening balance by batch, location and condition with earlier transactions as history only. Quarantine missing costs, uncertain dates, duplicate identifiers and unresolved references. Keep the old writer and scheduler disabled. Verify one configured candidate writer and one worker, with trading still frozen.
4. **Reconcile and test.** Capture opening controls and compare them with the frozen source and signed physical count. Start the candidate API and static bundle under the approved common HTTPS origin, with a private database and separate runtime role. Check readiness, sign-in, denied anonymous access, English/Sinhala/Tamil lookup, product detail, historical receipt link, inventory and inbox. Release only the authorized controlled transaction after reconciling opening records. Verify that one submitted request yields one committed invoice, payment applications and stock issue. Compare with the provider evidence and ledger, and recover an uncertain response with the original operation key.
5. **Supervise and close.** Supervise the first live receipt, inventory change and expense. Record their receipt, movement and expense references, approval, expected changes and observed effects. At day-end take a quiet closing snapshot and count the physically affected stock by lot, location and condition. Compare opening plus movements with closing balances, invoices with item snapshots, confirmed legs with settlement totals, credits with their original lines and payments, and eligible alerts with the inbox. Confirm that paid expenses stay in dated spending and that their alerts resolve. Record the owner's continue, pause or rollback decision.

## Opening and closing controls

Run the [read-only control query](../../dev/m12-pilot-controls.sql) from the backend directory through a privately configured `psql` service with authorized read access to the schema, including the invoice sequence. Choose the actual Colombo trading date. Save each result with its snapshot time in the restricted evidence store. Use decimal-safe tooling if processing the JSON. The stock and alert sections describe current state at capture time, even if the date selects a different day for financial and receiving totals.

```powershell
psql -X -qAt --dbname 'service=superpos_pilot_reader' --set trade_day=YYYY-MM-DD --file dev/m12-pilot-controls.sql
```

Use the report for control totals. Verify invoice identifiers, payment references, source IDs, line snapshots and affected alert subjects individually in the restricted reports. Check invoice sequence and sort-key bounds against the actual last issued invoice. Confirmed in-app records still need comparison against cash and the originating settlement channel.

| Control | Signed opening | Signed closing | Supporting evidence and variance |
| --- | --- | --- | --- |
| Source cutoff and report as-of, record counts, invoice sequence and first/last issued invoice | | | |
| Posted count, gross, discounts, original invoices, net sales, confirmed legs by method, credits and net collections | | | |
| Pending operations, unresolved settlements and duplicate confirmed references | | | |
| Receipt IDs and arrivals, delta batches, image inventory and configuration | | | |
| Physical count, available, held, damaged, expired and cost by SKU, batch and location, with signed movement deltas | | | |
| Dated expenses, active and resolved reminders, eligible delayed alerts | | | |

Record the owner and technical lead names, evidence location, opening authorization and time, closing sign-off and time, discrepancies and retests, decision and supervisor. Record reviewer, candidate digest and evidence separately for staging and for the actual pilot.

## Repeat the synthetic rehearsal

Use fresh loopback PostgreSQL and a new image directory. With synthetic credentials, apply migrations and repeat them, capture the opening SQL controls, and bootstrap the browser administrator. Serve the manifest's `web/browser` directory as an SPA and proxy `/api/` and `/readyz` to the packaged `superpos.exe serve`. Run one `superpos.exe worker`. The [backend setup](../../README.md) documents the migration URL, runtime URL, origin, image path and loopback sales setting.

From the frontend checkout, set `SUPERPOS_BROWSER_PORT` to the isolated web port, `SUPERPOS_CHROMIUM_PATH` to the installed Edge executable, `SUPERPOS_E2E_CATALOGUE_USERNAME` and `SUPERPOS_E2E_PASSWORD` to the synthetic administrator, and `SUPERPOS_E2E_ALERT_WORKER=1` and `SUPERPOS_ENABLE_DEVELOPMENT_SALES=1`. Run `npm.cmd run test:browser -- release-day.spec.ts --output=test-results/m12-pilot-browser`. Capture closing controls through the same read-only query. Use the [M11 recovery commands](M11_RELEASE.md#repeatable-staging-checks) for a separate restore rehearsal.

| Synthetic control | Expected |
| --- | --- |
| Opening fixture | 10 cartons at LKR 80.00 and 5 kg at LKR 100.00 in one receipt with two batches. Replay returns the same receipt. Carrying cost LKR 1,300.00. |
| Sale and credit | One invoice LKR 930.00, discount LKR 70.00, cash LKR 530.00 and card LKR 400.00, one LKR 315.00 cash credit. Net revenue and collections LKR 615.00. |
| Closing stock | 9 cartons physical, 7 saleable, 2 damaged. 5.500 kg available after the 1.250 kg follow-up receipt. Carrying cost LKR 1,270.00 across the two products, with no stock-to-ledger variance. |
| Expense and inbox | LKR 12,345,678.90 dated expense, its one reminder resolves on payment and the dated total remains. |

## Stop and recovery decisions

Stop affected posting for unauthorized access, missing paid sales, duplicate charges, negative stock, unexplained variances, corruption or missing recovery media. Preserve request IDs, timelines and verified provider evidence in the restricted incident record.

- Before any new activity, keep the freeze and return to the compatible prior application against the reconciled schema. If the schema is incompatible, restore into clean isolated storage, compare the signed opening controls and verify access before routing traffic.
- After paid activity or another accepted write, preserve the newer records and match every accepted or uncertain operation with its actual settlement and local facts. Use a compatible application rollback on the current database or repair forward. Replay verified missing work once under the original keys after resolving external uncertainty. Restoring an older snapshot over newer activity is prohibited.
- The owner and technical lead record clearance before reopening. Once traffic resumes, verify one writer, one scheduler, current ledger, healthy readiness and recovery coverage. Isolated restore and escalation procedures are in the [M11 recovery runbook](M11_RELEASE.md#backup-and-recovery-runbook).

## Monitoring and support transfer

Fill in names, primary and alternate contact routes, coverage in Colombo time, alert routing and backup access before the pilot. Verify that the alternate receives a test alarm and can locate the package, guide and backup without personal chat history.

| Trigger | First responder and action |
| --- | --- |
| Two failed readiness checks or server error rate above 1% for five minutes at normal volume | Operator checks host, database reachability, recent changes and connection saturation |
| p95 above 300 ms lookup, 1 s for 20-line sale excluding provider, or 2 s for filtered list/Dashboard for ten minutes | Technical lead checks locks, queries and queue time |
| No successful alert scan for ten minutes or an eligible alert older than five minutes | On-duty operator checks the worker, restarts if required and checks for missing or duplicate alerts |
| Unexplained stock, financial or access discrepancy | Store supervisor freezes affected posting and calls the technical lead and store owner |
| Archive gap over 15 minutes, missing verified daily backup, disk free below 20%, or missing capacity readings | Backup operator checks independent storage and protection of logs and backups |

| Coverage to assign | Primary name and contact | Alternate name and contact | Window / acknowledgment |
| --- | --- | --- | --- |
| Store supervisor and owner decision | | | |
| Platform, database and backup operations | | | |
| Application and checkout integration | | | |
| Provider escalation and financial reconciliation | | | |

During the first trading cycle, log incidents with time, effect, affected reference or request ID, owner, response and retest. Reconcile sales, stock and backup freshness daily. Review alerts, payments, access and slow queries weekly. Restore in isolation monthly and rehearse incidents quarterly.

Have a second authorized operator start the package, locate and verify the current release, restore the database/images/configuration independently, reconcile the example sale and reach the assigned support contact. Record the operator, timings, results and evidence for each action. The store owner signs both control snapshots and records the decision before ending supervision. The [progress register](PROGRESS.md) records the local rehearsal and actual pilot status.
