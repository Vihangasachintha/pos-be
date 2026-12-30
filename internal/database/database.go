package database

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

func Open(url string) (*sql.DB, error) {
	if url == "" {
		return nil, errors.New("database connection URL is required")
	}
	config, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, errors.New("invalid database connection configuration")
	}
	db := stdlib.OpenDB(*config)
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	return db, nil
}

// BeginReport uses the current filter values when planning interactive reads.
// Generic plans obscure selective predicates and can trigger costly JIT
// compilation on short requests.
func BeginReport(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `SELECT set_config('plan_cache_mode','force_custom_plan',true),
		set_config('jit','off',true)`); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return tx, nil
}

// Migrate applies pending SQL migrations under a PostgreSQL session lock.
func Migrate(ctx context.Context, db *sql.DB, files fs.FS) ([]*goose.MigrationResult, error) {
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, err
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, files, goose.WithSessionLocker(locker))
	if err != nil {
		return nil, err
	}
	return provider.Up(ctx)
}
