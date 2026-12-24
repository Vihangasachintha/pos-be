# Herath SuperPOS • Repository guide

## Start each task

1. Read this file and the relevant area guide before editing. The two Git repositories are `be/` and `fe/` under the local workspace. Read `fe/AGENTS.md` for UI work and `be/AGENTS.md` for service, worker, SQL or migration work. Read both for shared contracts, generated clients and end-to-end changes.
2. Identify the requested workflow (P01–P16), affected milestones, existing implementation, and a repeatable pass condition. Inspect nearby tests, manifests, lockfiles, CI, OpenAPI, migrations and the working tree. Respect local changes. Keep the diff limited to the task.
3. For a bug, reproduce it first where possible. For a feature, capture the expected result and a failure case. Treat this document as standing engineering guidance. It does not request implementation of the entire backlog.
4. Follow the user's explicit scope. Preserve compatible routes, data, terminology, shortcuts and integrations. When current behavior conflicts with the plan, document the difference and cover the transition with tests. Resolve material ambiguities about money, permissions, data loss or business policy before changing that behavior. Continue independent work.

## Project references

Locate the documents by title in the repository or supplied materials. Ignore download suffixes such as `(1)` and `(2)`. The rules below support ordinary work even when the original documents are absent. Never claim to have consulted an unavailable source.

| Reference | Use it for |
| --- | --- |
| Herath SuperPOS Development Plan v1.0 | Scope and decisions pp. 3–5, workflows pp. 6–15, contracts and posting pp. 16–19, dependencies pp. 20–25, tooling pp. 26–27, data and calculations pp. 28–44, security and release pp. 45–54 |
| Herath SuperPOS Quick Guide | P01–P16 navigation and proposed endpoints pp. 1–2. The diagrams on pp. 3–4 are abbreviated. |
| Herath SuperPOS Complete ERD | Physical names, keys, nullability, relationships and constraints. Cross-check against plan pp. 28–41 and actual migrations. |
| Herath SuperPOS V32 UI UX | Dashboard V32 visual system, interaction, responsive behavior and accessibility. Apply its presentation-only scope to visual tasks. Functional requirements come from the plan and current task. |

Use dated, approved decisions for changes to the baseline. Record new policy decisions with rationale, example, tests and migration impact. The plan identifies the Fields workbook as the source of exact field keys. Use the approved workbook or a verified repository mapping when changing the registry. Do not invent missing keys, translations, placements, tax policy or production figures.

## Product boundary

- First release covers one Sri Lankan supermarket, one administrator role with individual named accounts, LKR and the `Asia/Colombo` business calendar. Support English, Sinhala and Tamil throughout.
- Preserve the existing sale submission API. P11 is API-only. Provide browser workflows for administration, receiving, history, later payments, refunds and reporting. Existing checkout surfaces retain their behavior.
- Leave a new cashier screen, independent offline posting or sync, payment authorization, branch transfers, supplier purchase approvals, multiple roles, external messaging and loyalty accounting to explicitly commissioned work. A UI reference or future roadmap alone does not authorize new features.
- If the store server is unreachable, disable posting. Retain a draft only where safe. Recover an uncertain result with the original request key. Never mark a draft paid or reattempt an uncertain external charge.

## Architecture and shared contracts

- Prefer one modular Go application with a scheduled worker mode, private PostgreSQL and an Angular web client on the same HTTPS origin. Follow compatible existing tooling. Avoid unrelated rewrites, extra services, frameworks and infrastructure.
- Keep the API deployable from the backend repository and the Angular build deployable from the frontend repository. Integration uses versioned HTTP contracts. The backend owns the canonical OpenAPI documents and shared fixtures. The frontend keeps its generated types. Align exact repository revisions when verifying a release.
- Identity owns accounts and sessions. Settings owns language and field configuration. Catalogue owns categories, brands, products and suppliers. Inventory alone writes stock. Sales coordinates invoices, lines, payments and refunds through inventory commands. Expenses owns bills. Alerts owns notification state. Reporting reads committed data.
- Keep one authoritative implementation for money, stock eligibility, access and reporting. A UI preview cannot authorize a posting. Never run two writers against a live balance.
- Start a contract change with a representative request, response and compatibility test. Use versioned OpenAPI for new `/api/v1` operations. Maintain the legacy sales adapter. Regenerate typed clients with the repository tool and check for drift. Never hand-edit generated output.
- Use UUID strings, text identifiers preserving leading zeros, decimal strings for exact amounts, quantities and rates, ISO calendar dates and offset timestamps. Use a request ID for diagnostics and a stable operation key for safe retries. Translate stable error codes in the UI. Never include secrets or private customer data in errors or fixtures.
- Keep the baseline of 22 business tables, 190 stored columns and 29 foreign keys distinct from proposed technical additions. The 48 calculated entries, 170 field switches and 310 page placements are separate concepts. Fields govern presentation. Server authorization and financial rules remain in force.
- Use synthetic data in isolated development, CI and staging. Keep credentials, production data, backups and raw payment evidence out of version control, logs, screenshots and test output.

## Build order and integration gates

Use the row relevant to the task. Verify prerequisites before enabling a dependent writer. Existing capabilities can satisfy a prerequisite when tests demonstrate it.

| Stage | Work and pass condition |
| --- | --- |
| M01 | Inventory legacy routes, versions, identifiers and data mappings. Replay a sanitized sale. Agree on pricing, tax, rounding, expiry, operational decisions and fixtures. |
| M02 | P01–02 individual accounts, protected shell, profile and language. A revoked session cannot retrieve records. |
| M03 | P03–04 registry and suppliers. Reject stale settings and preserve historical supplier references. |
| M04 | P05–07 catalogue and price preview. A new SKU can exist with zero stock. |
| M05 | P07–08 receiving. Retrying a receipt leaves one set of batches, movements and balances. |
| M06 | P09–10 inventory, corrections, issue and return commands. Reconcile every balance and block expired lots. |
| M07 | P11 depends on M04 and M06. Post invoice, payments and stock atomically through the API. |
| M08 | P12–13 history, collections and credits. Trace each payment, allocation and partial return to its original sale. |
| M09 | P14–15 expenses and recoverable alerts depend on M02 and M06. Repeated scans produce one open notification per event and recipient. |
| M10 | P16 depends on M08 and M09. Dashboard totals match filtered lists across languages and day boundaries. |
| M11 | Rehearse upgrades, security, load, recovery and staff acceptance. Resolve critical and high-impact defects. |
| M12 | Supervised pilot of the tested build, reconciled opening and closing totals, owner sign-off and support handover. |

For an end-to-end feature, update the contract and tests, migration if needed, persistence, domain service, handler, generated client, page, translations and operator documentation together. For a presentation task, keep changes inside the UI. Leave unfinished routes disabled.

## Shared acceptance fixtures

Use these in tests only. Reuse the same fixtures across API and browser suites.

- **Sale and credit.** With no tax or fees, two cartons at LKR 350.00 with a 10% offer plus 0.750 kg at 400.00 give subtotal 1,000.00, discount 70.00 and total 930.00. Apply 530.00 cash and 400.00 card. Change the catalogue price. Return one carton for 315.00. On the same day, net sales and net collection are each 615.00. The original paid invoice and average ticket remain 930.00. Replays change nothing.
- **Stock.** Receive 10 units at 80 and 5 at 100 in two batches. Replay the second receipt. Expect 15 units worth 1,300.00. In a separate case, damage two of ten and dispose of one damaged unit. Expect nine physical, eight available and one damaged.
- **Visibility and dates.** Toggle Storage Location in two sessions. Preserve historical locations and reject stale saves. Hiding supplier phone leaves account phone visible. Two near-expiry batches of one SKU count as two batches and one product. Expiry blocks sale at the start of the local day even if the worker is down.

## Verification and handoff

- Discover commands from the actual README, CI, toolchain files and scripts. Run affected formatting, static analysis, builds and tests. Use isolated PostgreSQL for posting tests and a real browser for UI changes when available. Consult plan pp. 47–48 for T01–T20. Run the relevant failure paths, including retries and concurrency, before accepting posting changes.
- Check contract drift, translation parity and field coverage when relevant. Update examples, migrations, runbooks and decision records affected by the change. A mock-only flow cannot establish end-to-end completion.
- For release work, obtain independent review of access, money, inventory and destructive migrations. Require tested restore, rollback rehearsal, accepted languages, traceable totals and owner sign-off. Block release for unauthorized access, missing paid sales, unexplained differences, duplicate charges or negative stock. Preserve new trading data during recovery.
- Report changed behavior, affected paths, verification commands and results, evidence locations, limitations and any operational steps. Distinguish proposed targets from observed results. Never claim tests, reviews, migrations or deployments that did not occur.

## Manual phase commit handoff

1. Identify the requested phase and check its status in `be/docs/superpos/PROGRESS.md`. Passing verification gives a phase Verified status. When the owner explicitly approves the phase, record it as Accepted and prepare its commit handoff. A request for commit messages can be answered with drafts while acceptance is pending. Provide staging and commit commands after approval. The owner runs those commands manually, including any push.
2. Inspect each affected repository with read-only Git commands. Check the root, branch, working-tree changes, staged diff and recent commits. Match every proposed change to the approved phase. If the implementation is already committed, give its SHA and subject. A remaining acceptance record gets its own documentation message or command. Identify later-phase changes and unrelated staged work separately.
3. Match the format the owner requested. For messages, give separate **Backend (`be`)** and **Frontend (`fe`)** plain-text blocks for repositories with changes. Each block starts with `<type>(<phase>): <imperative summary>` using the lowercase phase ID, followed by a blank line and a substantive body. Name the actual features, behavior, compatibility or data guarantees affected in that repository. Finish with the checks that ran and passed. Include any material verification gap. Use the same message in the terminal handoff.
4. For terminal commands, identify the starting directory and label each repository. From the workspace root, use `git -C .\be` for backend and `git -C .\fe` for frontend. Give copy-ready PowerShell with real, scoped paths, followed by a staged-diff check and a separate commit command. Use one `-m` argument for the subject and one per body paragraph. Identify any shared files outside both repositories.
5. Scope staging to approved changes. If a file contains changes from multiple phases, provide a selective staging command and identify the exact approved lines. Check a supplied patch with `git apply --cached --check` before handoff. When unrelated changes are already staged, make that visible and ensure the proposed commit includes only the intended changes. Keep local credentials, private references without authorization, database files and build output out of commits.
