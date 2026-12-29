-- +goose Up
CREATE TABLE expenses (
    expense_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    expense_date date NOT NULL CHECK (isfinite(expense_date)),
    expense_description text NOT NULL CHECK (length(btrim(expense_description)) BETWEEN 1 AND 240),
    expense_amount numeric(18,2) NOT NULL CHECK (expense_amount > 0 AND expense_amount <> 'NaN'),
    due_date date CHECK (isfinite(due_date)),
    payment_status text NOT NULL DEFAULT 'unpaid' CHECK (payment_status IN ('paid','unpaid')),
    paid_at timestamptz CHECK (isfinite(paid_at)),
    notes text CHECK (length(notes) <= 2000),
    CHECK ((payment_status = 'paid') = (paid_at IS NOT NULL))
);
CREATE INDEX expense_register ON expenses (expense_date DESC, expense_id DESC);
CREATE INDEX expense_unpaid_due ON expenses (due_date, expense_id)
    WHERE payment_status = 'unpaid' AND due_date IS NOT NULL;

CREATE TABLE notification_settings (
    admin_id uuid PRIMARY KEY REFERENCES admin_accounts (admin_id) ON DELETE RESTRICT,
    low_stock_alerts_enabled boolean NOT NULL DEFAULT false,
    near_expiry_alerts_enabled boolean NOT NULL DEFAULT false,
    expiry_date_alerts_enabled boolean NOT NULL DEFAULT false,
    expiry_warning_days integer NOT NULL DEFAULT 30 CHECK (expiry_warning_days >= 0),
    expense_due_alerts_enabled boolean NOT NULL DEFAULT false,
    expense_warning_days integer NOT NULL DEFAULT 7 CHECK (expense_warning_days >= 0),
    notification_channel text NOT NULL DEFAULT 'in_app' CHECK (notification_channel = 'in_app'),
    notification_language text NOT NULL CHECK (notification_language IN ('en','si','ta'))
);

CREATE TABLE notifications (
    notification_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    admin_id uuid NOT NULL REFERENCES admin_accounts (admin_id) ON DELETE RESTRICT,
    notification_type text NOT NULL,
    product_id uuid REFERENCES products (product_id) ON DELETE RESTRICT,
    batch_id uuid REFERENCES stock_batches (batch_id) ON DELETE RESTRICT,
    expense_id uuid REFERENCES expenses (expense_id) ON DELETE RESTRICT,
    notification_channel text NOT NULL CHECK (notification_channel = 'in_app'),
    notification_language text NOT NULL CHECK (notification_language IN ('en','si','ta')),
    scheduled_at timestamptz NOT NULL CHECK (isfinite(scheduled_at)),
    delivery_status text NOT NULL CHECK (delivery_status IN ('queued','sent','failed')),
    sent_at timestamptz CHECK (isfinite(sent_at)),
    read_at timestamptz CHECK (isfinite(read_at)),
    resolved_at timestamptz CHECK (isfinite(resolved_at)),
    CHECK (num_nonnulls(product_id, batch_id, expense_id) = 1),
    CHECK ((product_id IS NOT NULL AND notification_type = 'low_stock')
        OR (batch_id IS NOT NULL AND notification_type IN ('near_expiry','expired'))
        OR (expense_id IS NOT NULL AND notification_type IN ('expense_due_soon','expense_due_today','expense_overdue'))),
    CHECK ((delivery_status = 'sent') = (sent_at IS NOT NULL)),
    CHECK (read_at IS NULL OR sent_at IS NOT NULL)
);
CREATE UNIQUE INDEX open_product_notification ON notifications (admin_id, notification_type, product_id)
    WHERE resolved_at IS NULL AND product_id IS NOT NULL;
CREATE UNIQUE INDEX open_batch_notification ON notifications (admin_id, notification_type, batch_id)
    WHERE resolved_at IS NULL AND batch_id IS NOT NULL;
CREATE UNIQUE INDEX open_expense_notification ON notifications (admin_id, notification_type, expense_id)
    WHERE resolved_at IS NULL AND expense_id IS NOT NULL;
CREATE INDEX notification_inbox ON notifications (admin_id, scheduled_at DESC, notification_id DESC);
CREATE INDEX notification_unread ON notifications (admin_id, read_at) WHERE resolved_at IS NULL;

-- Used by the expense register and the alert scan with the same Colombo trade day.
CREATE FUNCTION expense_due_state(payment text, deadline date, today date, warning_days integer)
RETURNS text LANGUAGE sql IMMUTABLE PARALLEL SAFE
RETURN CASE WHEN payment = 'paid' THEN 'paid'
    WHEN deadline IS NULL THEN 'undated'
    WHEN deadline < today THEN 'overdue'
    WHEN deadline = today THEN 'due_today'
    WHEN deadline - today <= warning_days THEN 'due_soon'
    ELSE 'open' END;

-- PostgreSQL publishes the wakeup only after commit. Periodic scans recover missed wakeups.
-- +goose StatementBegin
CREATE FUNCTION wake_alert_worker() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_notify('superpos_alerts', TG_TABLE_SCHEMA);
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER alert_stock_change AFTER INSERT OR UPDATE OF on_hand_quantity OR DELETE ON stock_balances
    FOR EACH STATEMENT EXECUTE FUNCTION wake_alert_worker();
CREATE TRIGGER alert_batch_change AFTER UPDATE OF expiry_date ON stock_batches
    FOR EACH STATEMENT EXECUTE FUNCTION wake_alert_worker();
CREATE TRIGGER alert_product_change AFTER INSERT OR UPDATE OF product_status, minimum_stock_quantity ON products
    FOR EACH STATEMENT EXECUTE FUNCTION wake_alert_worker();
CREATE TRIGGER alert_expense_change AFTER INSERT OR UPDATE OF due_date, payment_status ON expenses
    FOR EACH STATEMENT EXECUTE FUNCTION wake_alert_worker();
CREATE TRIGGER alert_preferences_change AFTER INSERT OR UPDATE ON notification_settings
    FOR EACH STATEMENT EXECUTE FUNCTION wake_alert_worker();
CREATE TRIGGER alert_language_change AFTER UPDATE ON language_settings
    FOR EACH STATEMENT EXECUTE FUNCTION wake_alert_worker();
CREATE TRIGGER alert_recipient_change AFTER UPDATE OF account_status ON admin_accounts
    FOR EACH STATEMENT EXECUTE FUNCTION wake_alert_worker();

GRANT SELECT, INSERT ON expenses TO superpos_app;
GRANT UPDATE (expense_date, expense_description, expense_amount, due_date, payment_status, paid_at, notes) ON expenses TO superpos_app;
GRANT SELECT, INSERT, UPDATE ON notification_settings TO superpos_app;
GRANT SELECT, INSERT ON notifications TO superpos_app;
GRANT UPDATE (notification_language, delivery_status, sent_at, read_at, resolved_at) ON notifications TO superpos_app;
