package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"herathsuperpos/backend/internal/alerts"
	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/httpapi"
	"herathsuperpos/backend/internal/identity"
	"herathsuperpos/backend/internal/sales"
	"herathsuperpos/backend/migrations"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		slog.Error(err.Error())
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	const usage = "usage: superpos serve | worker | migrate | bootstrap USERNAME FULL_NAME | admin-add USERNAME FULL_NAME | admin-status USERNAME STATUS"
	if len(args) == 3 {
		switch args[0] {
		case "bootstrap", "admin-add", "admin-status":
			return maintainAdmin(ctx, args, os.Stdin)
		}
	}
	if len(args) != 1 {
		return errors.New(usage)
	}
	switch args[0] {
	case "serve":
		return serve(ctx)
	case "worker":
		url := os.Getenv("SUPERPOS_DATABASE_URL")
		db, err := database.Open(url)
		if err != nil {
			return err
		}
		defer db.Close()
		return alerts.New(db).Run(ctx, url)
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
		return errors.New(usage)
	}
}

func maintainAdmin(ctx context.Context, args []string, input io.Reader) error {
	db, err := database.Open(os.Getenv("SUPERPOS_MIGRATION_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	if args[0] == "admin-status" {
		err = identity.SetAccountStatus(ctx, db, args[1], args[2])
	} else {
		password, readErr := bufio.NewReader(io.LimitReader(input, 1027)).ReadString('\n')
		if readErr != nil && readErr != io.EOF || len(password) > 1026 {
			return errors.New("pass the administrator password as one line on standard input")
		}
		if strings.HasSuffix(password, "\n") {
			password = strings.TrimSuffix(strings.TrimSuffix(password, "\n"), "\r")
		}
		err = identity.AddAdmin(ctx, db, args[1], args[2], password, args[0] == "bootstrap")
	}
	if err != nil {
		return safeMaintenanceError(err)
	}
	slog.Info("administrator maintenance complete", "operation", args[0])
	return nil
}

func safeMaintenanceError(err error) error {
	var invalid identity.FieldError
	switch {
	case errors.As(err, &invalid), errors.Is(err, identity.ErrBootstrapped),
		errors.Is(err, identity.ErrNeedsBootstrap), errors.Is(err, identity.ErrLastActive),
		errors.Is(err, identity.ErrUnknownAccount), errors.Is(err, identity.ErrUsernameUsed):
		return err
	default:
		return errors.New("administrator maintenance failed; check migration and database access")
	}
}

func serve(ctx context.Context) error {
	address := os.Getenv("SUPERPOS_HTTP_ADDR")
	if address == "" {
		address = "127.0.0.1:8080"
	}
	origin := os.Getenv("SUPERPOS_APP_ORIGIN")
	if err := httpapi.ValidateOrigin(origin, os.Getenv("SUPERPOS_ALLOW_LOCAL_HTTP") == "1"); err != nil {
		return err
	}
	if strings.HasPrefix(origin, "http://") {
		bind, _, err := net.SplitHostPort(address)
		if err != nil || !net.ParseIP(bind).IsLoopback() {
			return errors.New("local HTTP development requires a loopback IP for SUPERPOS_HTTP_ADDR")
		}
	}
	lifetime := 8 * time.Hour
	if configured := os.Getenv("SUPERPOS_SESSION_TTL"); configured != "" {
		var err error
		lifetime, err = time.ParseDuration(configured)
		if err != nil || lifetime < time.Minute || lifetime > 24*time.Hour {
			return errors.New("SUPERPOS_SESSION_TTL must be between 1m and 24h")
		}
	}
	db, err := database.Open(os.Getenv("SUPERPOS_DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	return serveHTTP(ctx, address, origin, lifetime, db)
}

func serveHTTP(ctx context.Context, address, origin string, lifetime time.Duration, db *sql.DB) error {
	imageDirectory := os.Getenv("SUPERPOS_PRODUCT_IMAGE_DIR")
	if imageDirectory == "" {
		imageDirectory = ".data/product-images"
	}
	identityService := identity.New(db, lifetime)
	handler := httpapi.NewWithCatalogueImages(db, identityService, origin, imageDirectory)
	if os.Getenv("SUPERPOS_ENABLE_DEVELOPMENT_SALES") == "1" {
		bind, _, err := net.SplitHostPort(address)
		if err != nil || !net.ParseIP(bind).IsLoopback() || !strings.HasPrefix(origin, "http://") {
			return errors.New("development sales require a loopback HTTP server and origin")
		}
		legacy, err := legacyProductIDs(os.Getenv("SUPERPOS_LEGACY_SALE_PRODUCT_IDS"))
		if err != nil {
			return err
		}
		handler = httpapi.NewWithSales(db, identityService, origin, imageDirectory, legacy)
	}
	server := &http.Server{
		Addr:              address,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    16 * 1024,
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

func legacyProductIDs(value string) (map[int64]string, error) {
	if value == "" {
		return nil, nil
	}
	invalid := errors.New("SUPERPOS_LEGACY_SALE_PRODUCT_IDS must map distinct positive legacy IDs to distinct product UUIDs")
	var configured map[string]string
	if json.Unmarshal([]byte(value), &configured) != nil || configured == nil {
		return nil, invalid
	}
	ids := make(map[int64]string, len(configured))
	targets := make(map[string]bool, len(configured))
	for old, product := range configured {
		id, err := strconv.ParseInt(old, 10, 64)
		product = strings.ToLower(product)
		if err != nil || id < 1 || id > 9_007_199_254_740_991 || strconv.FormatInt(id, 10) != old ||
			!sales.UUID.MatchString(product) || targets[product] {
			return nil, invalid
		}
		ids[id], targets[product] = product, true
	}
	return ids, nil
}
