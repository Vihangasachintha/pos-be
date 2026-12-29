package sales

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"herathsuperpos/backend/internal/database"
)

func paymentStatus(total, confirmed int64) string {
	switch {
	case total == confirmed:
		return "paid"
	case confirmed == 0:
		return "unpaid"
	default:
		return "partial"
	}
}

func (s Service) Collect(ctx context.Context, actor, trace, key, saleID string, p Payment) (PaymentReceipt, bool, error) {
	if !UUID.MatchString(saleID) {
		return PaymentReceipt{}, false, database.InvalidField("transaction_id")
	}
	saleID = strings.ToLower(saleID)
	p, err := normalizePayment(p, true)
	if err != nil {
		return PaymentReceipt{}, false, err
	}
	input := struct {
		Sale    string
		Payment Payment
	}{saleID, p}
	return database.RunCommand(ctx, s.db, "collect_sale_payment", actor, key, input, func(tx *sql.Tx, id string) (PaymentReceipt, string, error) {
		out, err := s.collect(ctx, tx, actor, trace, saleID, id, p)
		return out, out.ID, err
	})
}

func (s Service) collect(ctx context.Context, tx *sql.Tx, actor, trace, saleID, id string, p Payment) (PaymentReceipt, error) {
	var out PaymentReceipt
	var grand, status string
	err := tx.QueryRowContext(ctx, `SELECT grand_total::text,sale_status FROM sales WHERE transaction_id = $1 FOR UPDATE`, saleID).
		Scan(&grand, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return out, database.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if status != "posted" {
		return out, ErrSaleState
	}
	var confirmedAmount, pendingAmount string
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(payment_amount) FILTER (WHERE payment_status = 'confirmed'),0.00)::text,
		coalesce(sum(payment_amount) FILTER (WHERE payment_status = 'pending'),0.00)::text
		FROM sale_payments WHERE transaction_id = $1`, saleID).Scan(&confirmedAmount, &pendingAmount); err != nil {
		return out, err
	}
	var existing string
	if p.Reference != "" {
		var priorSale, priorAmount, priorStatus string
		err := tx.QueryRowContext(ctx, `SELECT payment_id,transaction_id,payment_amount::text,payment_status FROM sale_payments
			WHERE payment_method = $1 AND payment_reference = $2`, p.Method, p.Reference).
			Scan(&existing, &priorSale, &priorAmount, &priorStatus)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
		if err == nil && (priorSale != saleID || priorAmount != p.Amount || priorStatus != "pending" || p.Status == "pending") {
			return out, ErrReference
		}
	}
	if p.Status == "failed" && existing == "" {
		return out, ErrReference
	}
	total, confirmed, value := scaled(grand, 2), scaled(confirmedAmount, 2), scaled(p.Amount, 2)
	pending := scaled(pendingAmount, 2)
	if existing != "" {
		pending -= value
	}
	if p.Status != "failed" && value > total-confirmed-pending {
		return out, ErrBalance
	}
	if p.Status == "confirmed" {
		confirmed += value
	}
	at := s.now().UTC().Truncate(time.Microsecond)
	if existing != "" {
		id = existing
		if err := database.ExpectOne(tx.ExecContext(ctx, `UPDATE sale_payments SET payment_status = $2,
			payment_date_and_time = $3 WHERE payment_id = $1 AND payment_status = 'pending'`, id, p.Status, at)); err != nil {
			return out, err
		}
	} else if _, err := insertPayment(ctx, tx, saleID, id, at, p); err != nil {
		return out, err
	}
	out = PaymentReceipt{id, saleID, p.Amount, amount(total - confirmed), paymentStatus(total, confirmed), p.Status}
	if err := database.ExpectOne(tx.ExecContext(ctx, `UPDATE sales SET payment_status = $2 WHERE transaction_id = $1`,
		saleID, out.Status)); err != nil {
		return out, err
	}
	if err := database.Audit(ctx, tx, trace, "sale_payment_recorded", &actor, "sale_payment", &id); err != nil {
		return out, err
	}
	return out, nil
}

func insertPayment(ctx context.Context, tx *sql.Tx, saleID, id string, at time.Time, p Payment) (string, error) {
	err := tx.QueryRowContext(ctx, `INSERT INTO sale_payments (payment_id,transaction_id,payment_date_and_time,
		payment_method,payment_reference,payment_amount,payment_status)
		VALUES (coalesce(nullif($1,'')::uuid,gen_random_uuid()),$2,$3,$4,nullif($5,''),$6,$7) RETURNING payment_id`,
		id, saleID, at, p.Method, p.Reference, p.Amount, p.Status).Scan(&id)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.ConstraintName == "sale_payment_reference_unique" {
		return "", ErrReference
	}
	return id, err
}
