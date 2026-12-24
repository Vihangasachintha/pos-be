package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"herathsuperpos/backend/internal/identity"
)

func main() {
	if len(os.Args) != 4 {
		slog.Error("usage: seed-admin USERNAME FULL_NAME EMAIL")
		os.Exit(1)
	}
	line, err := bufio.NewReader(io.LimitReader(os.Stdin, 1027)).ReadString('\n')
	if (err != nil && err != io.EOF) || len(line) > 1026 {
		slog.Error("supply the development password as one UTF-8 line on standard input")
		os.Exit(1)
	}
	password := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	err = identity.SeedDevelopmentAdmin(ctx, os.Getenv("SUPERPOS_MIGRATION_URL"), os.Args[1], os.Args[2], os.Args[3], password)
	cancel()
	if err != nil {
		var field identity.FieldError
		switch {
		case errors.Is(err, identity.ErrBootstrapped), errors.Is(err, identity.ErrDevelopmentSeedTarget), errors.As(err, &field):
			slog.Error(err.Error())
		default:
			slog.Error("administrator seed failed; check local development database access")
		}
		os.Exit(1)
	}
	slog.Info("development administrator seeded")
}
