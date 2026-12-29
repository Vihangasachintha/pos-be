# M06 stock controls

## Inventory and movements

Open **Inventory** to see one row per SKU, including products that have never received stock. Search by product name, SKU, barcode or batch number. Supplier, location, receipt date and expiry filters apply before calculating quantities or values. Historical filters include inactive suppliers and locations. Cards summarize the entire filtered result, including when the table spans several pages.

Open **Stock details** to inspect the receipt, batch, condition and storage location. Physical stock includes every condition. Held, damaged and expired quantities can overlap. Available stock includes eligible saleable units of active products. Expiry takes effect at the start of the printed date in Colombo. The near-expiry display starts with the administrator's expiry warning window in Notifications, with a 30-day default for a new administrator. Inventory accepts a temporary override in Filters. The Dashboard links to Inventory using the saved window. [Dashboard reconciliation](M10_DASHBOARD.md)

Open **Stock movements** to search by product or batch and filter by reference, location, date or type. The newest entries appear first. Follow a receipt or offset reference from its movement. Each row shows the signed change, before and after quantities, historical unit cost, reason and administrator where those fields are enabled.

## Adjustments

1. Open the affected SKU and batch. Choose **Adjust stock** from the relevant location and condition.
2. For a count, choose the condition and enter the actual quantity counted. Enter 0 for an empty bucket. For damage or hold, begin with the saleable bucket. For disposal, begin with the condition the goods physically occupy and enter a supporting note.
3. Enter a reason and preview the change. Check each signed movement and the resulting balance before posting.
4. If stock changes, check the latest quantity, confirm the physical count again and request a fresh preview. If a posting remains unconfirmed, use **Retry posting** in the same browser tab so the original request and key can recover its result.
5. To correct a posted adjustment or disposal, use **Offset adjustment** on its movement. For a paired change the offset reverses both legs when the current balances permit it. The earlier movements remain in the ledger.

With Storage Location switched off, stock balances display as aggregates. A batch with more than one historical location requires opening Field Settings and enabling Storage Location to choose the affected bucket.

## Inventory service integration

The backend OpenAPI contract covers the overview, batch drill-down, movement history and adjustment workflow. [Stock controls contract](../../contracts/stock-controls.openapi.json)

`inventory.Service.Issue` and `inventory.Service.Return` use the caller’s PostgreSQL transaction. The caller authenticates the administrator, claims the parent command, passes its request ID, and rolls back the complete transaction on any error. For live posting pass a zero time so the service samples the clock after acquiring the product locks. An explicit trusted instant supports reproducible calendar fixtures. Use the returned `LineID` as the sale item ID for each batch split and retain the allocation movement IDs and historical costs. Issue uses earliest eligible expiry, then arrival time, batch ID and location ID. [Issue and return implementation](../../internal/inventory/issue_return.go)

For each physical return, pass the original sale, sale line and issue movement. The original movement limits cumulative returned quantity and supplies the batch and cost. A saleable return needs an inspected, active, unexpired batch. Use held or damaged for physically received units that cannot be sold. Returns restore the original location by default and can use an explicit active destination. The caller owns refund eligibility, payment handling and settlement. [Integration tests](../../internal/httpapi/stock_controls_integration_test.go)
