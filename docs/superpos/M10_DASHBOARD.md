# M10 | Dashboard and reconciliation

## Operator guide

Open **Dashboard** in the signed-in menu. The date at the top is the current business day in Asia/Colombo. The preview panels show their update times. **Refresh dashboard** reloads all panels together. When one panel fails, use **Retry** there. The other panels remain available, and the failed panel shows a request ID for support.

| Card | What it measures | Where its link goes |
| --- | --- | --- |
| Daily Revenue | Original list subtotals for the business day, less discounts once and confirmed merchandise credits posted on the day, excluding credited tax | Sales history, posted invoices for the displayed day. Compare **Net Sales** in the summary |
| Daily Transactions | Distinct posted invoices on the business day | The same posted Sales history scope. Split tenders are counted once |
| Daily Expenses | Dated expenses for the business day, including unpaid entries | Expenses filtered to the displayed expense date |
| Total Products | All catalogue SKUs, including inactive and zero-stock products | Unfiltered Products directory |
| Total Categories | All catalogue categories | Categories directory |
| Products Near Expiry | Distinct products with a positive batch whose future expiry is inside your warning window | Inventory filtered to **Near expiry**. The product total and the separate batch count can differ |
| Total Suppliers | Active suppliers | Suppliers filtered to **Active** |
| Expenses Due Soon | Unpaid dated bills due today through the end of your warning window, inclusive | Expenses filtered to **Upcoming** |
| Overdue Expenses | Unpaid dated bills with a deadline before today | Expenses filtered to **Overdue** |

Recent sales link to the invoice. Restocking shows active products with positive available stock at or below their minimum. Open a row for its stock details or use **View low stock** for the whole list. Expiring lots open the specific batch and its remaining quantities. Upcoming expenses open the expense record, with the earliest deadlines first.

The preview rows are limited to five per section. The cards and destination summaries cover all matches across pages. Each visit reads current committed records. A sale, payment, receipt, expense change or Colombo midnight between reads can change the live totals. Reload the dashboard before reconciling if the displayed business day or update time has changed.

In Sales history, **Total Collected** follows confirmed payment date and subtracts confirmed refunds including credited tax by refund date. **Average Transaction Value** uses original posted grand totals, divided by the distinct invoice count, and shows a dash for an empty period. **Gross Profit** uses historical issue costs and eligible returned costs. Unknown costs make profit unavailable. Damage and disposal remain visible as stock movements. Credits leave the original payment status intact.

## Administrator guide

Use **Field settings** to review the affected placements before saving. The dashboard cards have workbook field switches. The four previews use the same field keys as their source pages. Shared keys such as Product Name apply in every mapped placement. Changes refresh the dashboard in other open tabs. Re-enabling fields restores the stored values. A card stays readable when its own field is on and the filter required for the destination is hidden. Its link becomes available again when that filter is restored.

Set expiry and expense warning windows in **Notifications**. The windows also scope the dashboard and filtered Inventory and Expenses reads. They apply even when in-app delivery is off. Paid bills remain in dated spending and leave the deadline counts. Expiry eligibility uses the store clock independently of the alert worker.

Dashboard reads and Sales history are available to authenticated administrators. Servers with sales commands disabled expose read-only invoice detail. The existing development setting still controls sales posting, payment collection and refund commands.

For technical support, reproduce reconciliation with the same day and filter, and record the request ID. [Dashboard OpenAPI](../../contracts/dashboard.openapi.json) · [Workbook context map](M10_COVERAGE.json) · [Progress and evidence](PROGRESS.md)

Related workflows. [Stock controls](M06_STOCK_CONTROLS.md) · [Sales history](M08_SALES_HISTORY.md) · [Expenses and alerts](M09_EXPENSES_ALERTS.md)
