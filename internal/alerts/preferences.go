package alerts

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"

	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/settings"
)

type Service struct{ db *sql.DB }

func New(db *sql.DB) Service { return Service{db} }

type Preferences struct {
	LowStock    *bool   `json:"low_stock_alerts_enabled"`
	NearExpiry  *bool   `json:"near_expiry_alerts_enabled"`
	Expired     *bool   `json:"expiry_date_alerts_enabled"`
	ExpiryDays  *int    `json:"expiry_warning_days"`
	Expenses    *bool   `json:"expense_due_alerts_enabled"`
	ExpenseDays *int    `json:"expense_warning_days"`
	Channel     *string `json:"notification_channel"`
	Language    *string `json:"notification_language"`
	Revision    string  `json:"revision"`
}

var preferenceFields = []string{"low_stock_alerts_enabled", "near_expiry_alerts_enabled", "expiry_date_alerts_enabled",
	"expiry_warning_days", "expense_due_alerts_enabled", "expense_warning_days", "notification_channel", "notification_language"}

func Fields() []string { return append([]string(nil), preferenceFields...) }

func (p *Preferences) fields() []any {
	return []any{&p.LowStock, &p.NearExpiry, &p.Expired, &p.ExpiryDays, &p.Expenses, &p.ExpenseDays, &p.Channel, &p.Language}
}

func readPreferences(ctx context.Context, tx *sql.Tx, actor string) (Preferences, error) {
	var out Preferences
	err := tx.QueryRowContext(ctx, `SELECT coalesce(s.low_stock_alerts_enabled, false),
		coalesce(s.near_expiry_alerts_enabled, false), coalesce(s.expiry_date_alerts_enabled, false),
		coalesce(s.expiry_warning_days, 30), coalesce(s.expense_due_alerts_enabled, false),
		coalesce(s.expense_warning_days, 7), coalesce(s.notification_channel, 'in_app'),
		coalesce(s.notification_language, a.preferred_language)
		FROM admin_accounts a LEFT JOIN notification_settings s USING (admin_id) WHERE a.admin_id=$1`, actor).
		Scan(out.fields()...)
	if err == nil {
		out.Revision, err = database.Revision(out)
	}
	return out, err
}

func visiblePreferences(p Preferences, v settings.Visibility, policy settings.LanguageOptions) Preferences {
	if !policy.Enabled(*p.Language) {
		p.Language = &policy.Default
	}
	for i, field := range p.fields() {
		if !v.Enabled(preferenceFields[i]) {
			switch target := field.(type) {
			case **bool:
				*target = nil
			case **string:
				*target = nil
			case **int:
				*target = nil
			}
		}
	}
	return p
}

func (s Service) Preferences(ctx context.Context, actor string) (Preferences, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return Preferences{}, err
	}
	defer tx.Rollback()
	p, err := readPreferences(ctx, tx, actor)
	if err != nil {
		return Preferences{}, err
	}
	v, err := settings.ReadVisibility(ctx, tx)
	if err != nil {
		return Preferences{}, err
	}
	policy, err := settings.ReadLanguages(ctx, tx)
	if err != nil {
		return Preferences{}, err
	}
	return visiblePreferences(p, v, policy.LanguageOptions), tx.Commit()
}

func (s Service) SavePreferences(ctx context.Context, actor, trace, key, revision string, changes map[string]json.RawMessage) (Preferences, error) {
	input := struct {
		Revision string
		Changes  map[string]json.RawMessage
	}{revision, changes}
	var visibility settings.Visibility
	var languages settings.LanguageOptions
	out, replay, err := database.RunCommand(ctx, s.db, "save_notification_settings", actor, key, input,
		func(tx *sql.Tx, _ string) (Preferences, string, error) {
			if err := settings.LockConfiguration(ctx, tx, false); err != nil {
				return Preferences{}, "", err
			}
			var locked bool
			if err := tx.QueryRowContext(ctx, "SELECT true FROM admin_accounts WHERE admin_id=$1 FOR NO KEY UPDATE", actor).Scan(&locked); err != nil {
				return Preferences{}, "", err
			}
			p, err := readPreferences(ctx, tx, actor)
			if err != nil {
				return Preferences{}, "", err
			}
			if p.Revision != revision {
				return Preferences{}, "", database.ErrStale
			}
			v, err := settings.ReadVisibility(ctx, tx)
			if err != nil {
				return Preferences{}, "", err
			}
			policy, err := settings.ReadLanguages(ctx, tx)
			if err != nil {
				return Preferences{}, "", err
			}
			visibility, languages = v, policy.LanguageOptions
			changed := make([]string, 0, len(changes))
			for i, target := range p.fields() {
				field := preferenceFields[i]
				if value, ok := changes[field]; ok {
					if !v.Enabled(field) {
						return Preferences{}, "", database.HiddenField(field)
					}
					if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || json.Unmarshal(value, target) != nil {
						return Preferences{}, "", database.InvalidField(field)
					}
					changed = append(changed, field)
				}
			}
			switch {
			case *p.ExpiryDays < 0 || *p.ExpiryDays > 2147483647:
				return Preferences{}, "", database.InvalidField("expiry_warning_days")
			case *p.ExpenseDays < 0 || *p.ExpenseDays > 2147483647:
				return Preferences{}, "", database.InvalidField("expense_warning_days")
			case *p.Channel != "in_app":
				return Preferences{}, "", database.InvalidField("notification_channel")
			case changes["notification_language"] != nil && !policy.Enabled(*p.Language):
				return Preferences{}, "", database.InvalidField("notification_language")
			}
			if !policy.Enabled(*p.Language) && v.Enabled("notification_language") {
				p.Language = &policy.Default
			}
			if err := database.ExpectOne(tx.ExecContext(ctx, `INSERT INTO notification_settings (
				admin_id, low_stock_alerts_enabled, near_expiry_alerts_enabled, expiry_date_alerts_enabled,
				expiry_warning_days, expense_due_alerts_enabled, expense_warning_days, notification_channel, notification_language
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
			ON CONFLICT (admin_id) DO UPDATE SET low_stock_alerts_enabled=$2, near_expiry_alerts_enabled=$3,
				expiry_date_alerts_enabled=$4, expiry_warning_days=$5, expense_due_alerts_enabled=$6,
				expense_warning_days=$7, notification_channel=$8, notification_language=$9`,
				actor, p.LowStock, p.NearExpiry, p.Expired, p.ExpiryDays, p.Expenses, p.ExpenseDays, p.Channel, p.Language)); err != nil {
				return Preferences{}, "", err
			}
			p, err = readPreferences(ctx, tx, actor)
			if err != nil {
				return Preferences{}, "", err
			}
			return p, actor, database.Audit(ctx, tx, trace, "save_notification_settings", &actor, "notification_settings", &actor, changed...)
		})
	if err != nil {
		return Preferences{}, err
	}
	if replay {
		tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		if err != nil {
			return Preferences{}, err
		}
		defer tx.Rollback()
		visibility, err = settings.ReadVisibility(ctx, tx)
		if err != nil {
			return Preferences{}, err
		}
		policy, err := settings.ReadLanguages(ctx, tx)
		if err != nil {
			return Preferences{}, err
		}
		languages = policy.LanguageOptions
		if err := tx.Commit(); err != nil {
			return Preferences{}, err
		}
	}
	return visiblePreferences(out, visibility, languages), nil
}
