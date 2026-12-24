package identity

import (
	"errors"
	"testing"
)

func TestDevelopmentSeedRejectsOtherTargets(t *testing.T) {
	for _, target := range []string{
		"",
		"postgres://superpos_migrator@db.example.invalid/superpos_dev?sslmode=disable",
		"postgres://superpos_migrator@127.0.0.1/superpos_test?sslmode=disable",
		"postgres://superpos_app@127.0.0.1/superpos_dev?sslmode=disable",
		"postgres://superpos_migrator@127.0.0.1,db.example.invalid/superpos_dev?sslmode=disable",
	} {
		err := SeedDevelopmentAdmin(t.Context(), target, "example", "Example Administrator", "admin@example.invalid", "sample-pass2")
		if !errors.Is(err, ErrDevelopmentSeedTarget) {
			t.Fatalf("target %q was not refused: %v", target, err)
		}
	}
}

func TestOperatorBootstrapRetainsPasswordMinimum(t *testing.T) {
	err := AddAdmin(t.Context(), nil, "example", "Example Administrator", "sample-pass2", true)
	if !errors.Is(err, FieldError("new_password")) {
		t.Fatalf("operator bootstrap accepted a development-length password: %v", err)
	}
}
