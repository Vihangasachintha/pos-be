package alerts

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/settings"
)

type Event struct {
	ID          string     `json:"notification_id"`
	Type        *string    `json:"notification_type"`
	Product     *string    `json:"product_id"`
	Batch       *string    `json:"batch_id"`
	Expense     *string    `json:"expense_id"`
	ProductName *string    `json:"product_name"`
	BatchNumber *string    `json:"batch_number"`
	Description *string    `json:"expense_description"`
	Language    string     `json:"notification_language"`
	Status      *string    `json:"delivery_status"`
	Scheduled   *time.Time `json:"scheduled_at"`
	Sent        *time.Time `json:"sent_at"`
	Read        *time.Time `json:"read_at"`
	Resolved    *time.Time `json:"resolved_at"`
	Unread      bool       `json:"unread"`
	Active      bool       `json:"active"`
}

type Inbox struct {
	Items  []Event `json:"items"`
	Unread int     `json:"unread_count"`
	Next   string  `json:"next_cursor,omitempty"`
}

func (s Service) Inbox(ctx context.Context, actor, state, cursor string, limit int) (Inbox, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return Inbox{}, err
	}
	defer tx.Rollback()
	v, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		return Inbox{}, err
	}
	out := Inbox{Items: []Event{}}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM notifications
		WHERE admin_id=$1 AND delivery_status='sent' AND read_at IS NULL AND resolved_at IS NULL`, actor).Scan(&out.Unread); err != nil {
		return Inbox{}, err
	}
	rows, err := tx.QueryContext(ctx, `WITH inbox AS (
		SELECT n.*, CASE WHEN CASE n.notification_language WHEN 'en' THEN l.english_enabled
			WHEN 'si' THEN l.sinhala_enabled ELSE l.tamil_enabled END
			THEN n.notification_language ELSE l.default_language END AS locale, l.default_language
		FROM notifications n CROSS JOIN language_settings l
		WHERE n.admin_id=$1 AND n.delivery_status='sent'
			AND ($2='all' OR ($2='resolved' AND n.resolved_at IS NOT NULL) OR
				(n.resolved_at IS NULL AND ($2='active' OR ($2='unread' AND n.read_at IS NULL))))
			AND (nullif($3,'') IS NULL OR (n.scheduled_at, n.notification_id) <
				(SELECT scheduled_at, notification_id FROM notifications WHERE admin_id=$1 AND notification_id=nullif($3,'')::uuid))
		ORDER BY n.scheduled_at DESC, n.notification_id DESC LIMIT $4
	)
	SELECT n.notification_id, n.notification_type, p.product_id, n.batch_id, n.expense_id,
		coalesce(CASE n.locale WHEN 'en' THEN p.product_name_english WHEN 'si' THEN p.product_name_sinhala ELSE p.product_name_tamil END,
			CASE n.default_language WHEN 'en' THEN p.product_name_english WHEN 'si' THEN p.product_name_sinhala ELSE p.product_name_tamil END,
			p.product_name_english, p.product_name_sinhala, p.product_name_tamil),
		b.batch_number, e.expense_description, n.locale, n.delivery_status,
		n.scheduled_at, n.sent_at, n.read_at, n.resolved_at
	FROM inbox n LEFT JOIN stock_batches b USING (batch_id)
	LEFT JOIN products p ON p.product_id=coalesce(n.product_id,b.product_id)
	LEFT JOIN expenses e USING (expense_id)
	ORDER BY n.scheduled_at DESC, n.notification_id DESC`, actor, state, cursor, limit+1)
	if err != nil {
		return Inbox{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var x Event
		if err := rows.Scan(&x.ID, &x.Type, &x.Product, &x.Batch, &x.Expense, &x.ProductName, &x.BatchNumber,
			&x.Description, &x.Language, &x.Status, &x.Scheduled, &x.Sent, &x.Read, &x.Resolved); err != nil {
			return Inbox{}, err
		}
		x.Unread, x.Active = x.Read == nil, x.Resolved == nil
		for key, field := range map[string]**string{
			"notification_type": &x.Type, "product_name": &x.ProductName, "batch_number": &x.BatchNumber,
			"expense_description": &x.Description, "delivery_status": &x.Status,
		} {
			if !v.Enabled(key) {
				*field = nil
			}
		}
		for key, field := range map[string]**time.Time{
			"scheduled_at": &x.Scheduled, "sent_at": &x.Sent, "read_at": &x.Read, "resolved_at": &x.Resolved,
		} {
			if !v.Enabled(key) {
				*field = nil
			}
		}
		out.Items = append(out.Items, x)
	}
	if err := rows.Err(); err != nil {
		return Inbox{}, err
	}
	if len(out.Items) > limit {
		out.Next = out.Items[limit-1].ID
		out.Items = out.Items[:limit]
	}
	return out, tx.Commit()
}

func (s Service) MarkRead(ctx context.Context, actor, trace, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var readAt *time.Time
	err = tx.QueryRowContext(ctx, `SELECT read_at FROM notifications WHERE admin_id=$1
		AND notification_id=$2 AND delivery_status='sent' FOR UPDATE`, actor, id).Scan(&readAt)
	if errors.Is(err, sql.ErrNoRows) {
		return database.ErrNotFound
	}
	if err != nil {
		return err
	}
	if readAt == nil {
		if err := database.ExpectOne(tx.ExecContext(ctx, `UPDATE notifications SET read_at=clock_timestamp()
			WHERE admin_id=$1 AND notification_id=$2`, actor, id)); err != nil {
			return err
		}
		if err := database.Audit(ctx, tx, trace, "read_notification", &actor, "notification", &id, "read_at"); err != nil {
			return err
		}
	}
	return tx.Commit()
}
