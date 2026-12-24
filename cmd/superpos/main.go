package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"time"

	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/httpapi"
	"herathsuperpos/backend/migrations"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		slog.Error(err.Error())
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: superpos serve | migrate")
	}
	switch args[0] {
	case "serve":
		return serve(ctx)
	case "migrate":
		db, err := database.Open(os.Getenv("SUPERPOS_MIGRATION_URL"))
		if err != nil {
			return err
		}
		defer db.Close()
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		results, err := database.Migrate(ctx, db, migrations.Files)
		if err != nil {
			return errors.New("database migration failed; check isolated database connectivity and migration SQL")
		}
		slog.Info("database migration complete", "applied", len(results))
		return nil
	default:
		return errors.New("usage: superpos serve | migrate")
	}
}

func serve(ctx context.Context) error {
	db, err := database.Open(os.Getenv("SUPERPOS_DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()

	address := os.Getenv("SUPERPOS_HTTP_ADDR")
	if address == "" {
		address = "127.0.0.1:8080"
	}
	server := &http.Server{
		Addr:              address,
		Handler:           httpapi.New(db),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       time.Minute,
	}
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	slog.Info("starting HTTP server", "address", address)

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}
