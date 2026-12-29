package alerts

import (
	"context"
	"time"
)

const scanEvents = `
WITH clock AS (
	SELECT $1::timestamptz AS at, ($1::timestamptz AT TIME ZONE 'Asia/Colombo')::date AS today
), prefs AS (
	SELECT s.*, CASE s.notification_language WHEN 'en' THEN l.english_enabled
		WHEN 'si' THEN l.sinhala_enabled ELSE l.tamil_enabled END AS locale_enabled, l.default_language
	FROM notification_settings s JOIN admin_accounts a USING (admin_id)
	CROSS JOIN language_settings l
	WHERE a.account_status = 'active'
), stock AS (
	SELECT b.product_id, b.batch_id, lot.expiry_date,
		sum(b.on_hand_quantity) FILTER (WHERE stock_is_available(
			p.product_status, b.stock_condition, b.on_hand_quantity, lot.expiry_date, clock.today)) AS available
	FROM stock_balances b JOIN stock_batches lot USING (batch_id, product_id) JOIN products p USING (product_id)
	CROSS JOIN clock
	WHERE b.on_hand_quantity > 0
	GROUP BY b.product_id, b.batch_id, lot.expiry_date
), product_stock AS (
	SELECT product_id, sum(available) AS available FROM stock GROUP BY product_id
), expense_states AS (
	SELECT s.admin_id, e.expense_id,
		expense_due_state(e.payment_status, e.due_date, clock.today, s.expense_warning_days) AS state
	FROM prefs s CROSS JOIN clock
	JOIN expenses e ON e.payment_status = 'unpaid' AND e.due_date IS NOT NULL
		AND e.due_date - clock.today <= s.expense_warning_days
	WHERE s.expense_due_alerts_enabled
), conditions AS (
	SELECT s.admin_id, 'low_stock'::text AS kind, p.product_id AS subject
	FROM prefs s CROSS JOIN products p LEFT JOIN product_stock a USING (product_id)
	WHERE s.low_stock_alerts_enabled AND p.product_status = 'active'
		AND coalesce(a.available, 0) <= p.minimum_stock_quantity
	UNION ALL
	SELECT s.admin_id, CASE WHEN a.expiry_date <= clock.today THEN 'expired' ELSE 'near_expiry' END, a.batch_id
	FROM prefs s CROSS JOIN clock
	JOIN stock a ON (s.expiry_date_alerts_enabled AND a.expiry_date <= clock.today)
		OR (s.near_expiry_alerts_enabled AND a.expiry_date > clock.today
			AND a.expiry_date - clock.today <= s.expiry_warning_days)
	UNION ALL
	SELECT admin_id, 'expense_' || state, expense_id FROM expense_states
	WHERE state IN ('due_soon','due_today','overdue')
), active AS (
	SELECT c.*, CASE WHEN p.locale_enabled THEN p.notification_language ELSE p.default_language END AS locale,
		CASE WHEN c.kind = 'low_stock' THEN c.subject END AS product_id,
		CASE WHEN c.kind IN ('expired','near_expiry') THEN c.subject END AS batch_id,
		CASE WHEN c.kind LIKE 'expense_%' THEN c.subject END AS expense_id
	FROM conditions c JOIN prefs p USING (admin_id)
), existing AS (
	SELECT n.notification_id, a.locale, a.subject IS NOT NULL AS eligible
	FROM notifications n LEFT JOIN active a ON a.admin_id = n.admin_id AND a.kind = n.notification_type
		AND a.subject = coalesce(n.product_id, n.batch_id, n.expense_id)
	WHERE n.resolved_at IS NULL
), refreshed AS (
	UPDATE notifications n
	SET resolved_at = CASE WHEN e.eligible THEN NULL ELSE clock.at END,
		delivery_status = CASE WHEN e.eligible THEN 'sent' ELSE n.delivery_status END,
		sent_at = CASE WHEN e.eligible THEN clock.at ELSE n.sent_at END,
		notification_language = CASE WHEN e.eligible THEN e.locale ELSE n.notification_language END
	FROM existing e CROSS JOIN clock
	WHERE n.notification_id = e.notification_id
		AND (NOT e.eligible OR (n.delivery_status <> 'sent' AND n.scheduled_at <= clock.at))
)
INSERT INTO notifications (admin_id, notification_type, product_id, batch_id, expense_id,
	notification_channel, notification_language, scheduled_at, delivery_status, sent_at)
SELECT a.admin_id, a.kind, a.product_id, a.batch_id, a.expense_id, 'in_app', a.locale, clock.at, 'sent', clock.at
FROM active a CROSS JOIN clock
WHERE NOT EXISTS (
	SELECT FROM notifications n WHERE n.admin_id = a.admin_id AND n.notification_type = a.kind
		AND coalesce(n.product_id, n.batch_id, n.expense_id) = a.subject AND n.resolved_at IS NULL
)
ON CONFLICT DO NOTHING`

// Scan reconciles the current committed conditions and publishes eligible in-app events
// in one transaction. A zero clock captures database time after acquiring the scan lock.
func (s Service) Scan(ctx context.Context, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(93009, hashtext(current_schema()))"); err != nil {
		return err
	}
	if at.IsZero() {
		if err := tx.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&at); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, scanEvents, at); err != nil {
		return err
	}
	return tx.Commit()
}
