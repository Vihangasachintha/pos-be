# M09 expenses and notifications

## Expense register

Choose **Expenses** in the sidebar. Record a description, positive LKR amount and expense date. Add a deadline and notes when available. Use **Edit expense** to change the entry or record payment. Select **Paid** and enter the actual Colombo payment time. If you correct an entry back to **Unpaid**, saving clears its recorded payment time.

The expense date determines when the amount appears in the register's spending totals, including while the bill is unpaid. Date filters include both endpoints. The deadline is a separate calendar date. **Due within warning period** includes today and the following days in the administrator's warning window. An unpaid bill is overdue the day after its deadline. Undated entries have no reminders.

If a save has an uncertain result, use **Retry** on the saved request. The tab uses the same operation key and payload, including after a reload. For a revision conflict, review the latest saved record and reapply the intended edits. Required fields hidden in Field settings must be shown before adding an expense. Existing hidden values stay stored during ordinary edits.

## Inbox and preferences

Choose **Notifications** and save the alerts you want to receive. Development defaults are opt-in, with a 30-day expiry warning and a 7-day bill warning. Production choices require owner review. The notification language is independent of the current display language. If a language is disabled in store settings, alerts fall back to the enabled store default. A zero expiry warning gives no advance notice. Turn on expiry-date alerts to receive a notice on the date itself. The expiry and bill warning windows also scope Dashboard counts and their filtered destinations. [Dashboard reconciliation](M10_DASHBOARD.md)

An active notice links to the expense or to inventory details for its product or batch. **Mark as read** acknowledges the notice. Use **Resolved** to review past conditions. Low-stock notices resolve after stock rises above the minimum or the SKU is deactivated. Expiry notices apply to batches with physical stock and resolve on depletion or an expiry correction. The bill reminder advances from due soon to due today to overdue and resolves when the bill is paid or its deadline is changed outside the warning period.

## Run the worker

Install migration 00013 with the migrator role and reconcile any imported expenses, products, batches and opening balances before starting a scheduler. The migration itself adds no business events or transactions. In the disposable or local development environment, start the API in one terminal and run the worker in a second terminal from `be`.

```powershell
.\start-backend.ps1 -Worker
```

For a managed service, run the same release binary as `superpos worker` with the runtime `SUPERPOS_DATABASE_URL`. Run one configured worker per store. A second worker can overlap during a restart without creating duplicate open events. Publication is transactional with reconciliation. The worker uses committed balance changes, checks once on startup and at Colombo midnight, and scans once a minute for recovery. If it stops, restart it and check the active and resolved inbox. Check service logs for database retries and confirm an eligible synthetic test event in an isolated environment.

The API is described in the [M09 OpenAPI contract](../../contracts/expenses-alerts.openapi.json). The alert worker only publishes to the in-app inbox. The worker's schedule, spending totals, payment state and inventory eligibility can be verified independently.
