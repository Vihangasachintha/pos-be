package identity

import (
	"context"
	"errors"
	"net"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

var ErrDevelopmentSeedTarget = errors.New("administrator seeding requires the loopback superpos_dev database and its migrator role")

// SeedDevelopmentAdmin provisions only the first administrator in the local development database.
// The development passphrase allowance is specific to this entry point.
func SeedDevelopmentAdmin(ctx context.Context, databaseURL, username, name, email, password string) error {
	config, err := pgx.ParseConfig(databaseURL)
	if databaseURL == "" || err != nil || config.Database != "superpos_dev" || config.User != "superpos_migrator" ||
		!net.ParseIP(config.Host).IsLoopback() || len(config.Fallbacks) != 0 {
		return ErrDevelopmentSeedTarget
	}
	if !validPassword(password) || utf8.RuneCountInString(password) < 12 || strings.TrimSpace(password) == "" {
		return FieldError("new_password")
	}
	if strings.TrimSpace(email) == "" {
		return FieldError("email_address")
	}
	db := stdlib.OpenDB(*config)
	defer db.Close()
	return createAdmin(ctx, db, username, name, email, password, true, "admin_development_seeded")
}
