//go:build integration

package database_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"herathsuperpos/backend/internal/database"
	"herathsuperpos/backend/internal/httpapi"
	"herathsuperpos/backend/migrations"
)

func TestMigrationLifecycle(t *testing.T) {
	url := os.Getenv("SUPERPOS_TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("SUPERPOS_TEST_DATABASE_URL must point to the isolated superpos_test database")
	}
	config, err := pgx.ParseConfig(url)
	if err != nil || config.Database != "superpos_test" {
		t.Fatal("invalid configuration for the isolated superpos_test database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatal(err)
	}
	schema := "m01_" + hex.EncodeToString(suffix[:])
	admin := stdlib.OpenDB(*config)
	defer admin.Close()
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.ExecContext(cleanup, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("drop disposable schema: %v", err)
		}
	}()
	config.RuntimeParams["search_path"] = schema
	db := stdlib.OpenDB(*config)
	defer db.Close()

	baseline, err := migrations.Files.ReadFile("00001_baseline.sql")
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{"00001_baseline.sql": {Data: baseline}}
	first, err := database.Migrate(ctx, db, files)
	if err != nil || len(first) != 1 {
		t.Fatalf("fresh migration: applied %d, error %v", len(first), err)
	}
	repeat, err := database.Migrate(ctx, db, files)
	if err != nil || len(repeat) != 0 {
		t.Fatalf("repeated migration: applied %d, error %v", len(repeat), err)
	}
	assertVersion := func(want int) {
		t.Helper()
		var version int
		err := db.QueryRowContext(ctx, "SELECT max(version_id) FROM goose_db_version WHERE is_applied").Scan(&version)
		if err != nil || version != want {
			t.Fatalf("applied version: got %d, want %d, error %v", version, want, err)
		}
	}
	assertTable := func(name string, want bool) {
		t.Helper()
		var exists bool
		err := db.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", name).Scan(&exists)
		if err != nil || exists != want {
			t.Fatalf("table %s exists: got %t, want %t, error %v", name, exists, want, err)
		}
	}
	assertVersion(1)

	files["00002_probe.sql"] = &fstest.MapFile{Data: []byte("-- +goose Up\nCREATE TABLE migration_probe (id integer PRIMARY KEY);\nINSERT INTO migration_probe VALUES (1), (1);\n")}
	if _, err := database.Migrate(ctx, db, files); err == nil {
		t.Fatal("duplicate primary key should fail migration")
	}
	assertTable("migration_probe", false)
	assertVersion(1)

	delete(files, "00002_probe.sql")
	identitySQL, err := migrations.Files.ReadFile("00002_identity.sql")
	if err != nil {
		t.Fatal(err)
	}
	files["00002_identity.sql"] = &fstest.MapFile{Data: identitySQL}
	upgrade, err := database.Migrate(ctx, db, files)
	if err != nil || len(upgrade) != 1 {
		t.Fatalf("upgrade: applied %d, error %v", len(upgrade), err)
	}
	assertVersion(2)
	for _, name := range []string{"admin_accounts", "admin_sessions", "audit_events"} {
		assertTable(name, true)
	}
	var valid bool
	if _, err := db.ExecContext(ctx, `
		INSERT INTO admin_accounts (full_name, username, password_hash, phone_number, preferred_language)
		VALUES ('Synthetic Administrator', 'm03.upgrade', 'fixture-only', '0712345678', 'ta')
	`); err != nil {
		t.Fatal(err)
	}
	m03, err := migrations.Files.ReadFile("00003_administration.sql")
	if err != nil {
		t.Fatal(err)
	}
	files["00003_administration.sql"] = &fstest.MapFile{Data: m03}
	upgrade, err = database.Migrate(ctx, db, files)
	if err != nil || len(upgrade) != 1 {
		t.Fatalf("M02 to M03 upgrade: applied %d, error %v", len(upgrade), err)
	}
	assertVersion(3)
	for _, name := range []string{"language_settings", "field_settings", "suppliers"} {
		assertTable(name, true)
	}
	if err := db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM admin_accounts WHERE username = 'm03.upgrade'
			AND phone_number = '0712345678' AND preferred_language = 'ta')
			AND (SELECT count(*) FROM field_settings WHERE enabled) = 170
			AND (SELECT count(*) FROM language_settings WHERE default_language = 'en'
				AND english_enabled AND sinhala_enabled AND tamil_enabled) = 1`).Scan(&valid); err != nil || !valid {
		t.Fatalf("upgrade should preserve administrators and seed the M03 configuration: %t, %v", valid, err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO suppliers (company_name) VALUES ('Synthetic Supplier'); UPDATE field_settings SET enabled = false WHERE field_key = 'barcode'"); err != nil {
		t.Fatal(err)
	}
	m04, err := migrations.Files.ReadFile("00004_catalogue.sql")
	if err != nil {
		t.Fatal(err)
	}
	files["00004_catalogue.sql"] = &fstest.MapFile{Data: m04}
	upgrade, err = database.Migrate(ctx, db, files)
	if err != nil || len(upgrade) != 1 {
		t.Fatalf("M03 to M04 upgrade: applied %d, error %v", len(upgrade), err)
	}
	assertVersion(4)
	for _, name := range []string{"categories", "brands", "products"} {
		assertTable(name, true)
	}
	for _, name := range []string{"stock_movements", "stock_balances", "stock_batches"} {
		assertTable(name, false)
	}
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM suppliers WHERE company_name = 'Synthetic Supplier')
		AND EXISTS (SELECT FROM field_settings WHERE field_key = 'barcode' AND NOT enabled)
		AND NOT EXISTS (SELECT FROM products)`).Scan(&valid); err != nil || !valid {
		t.Fatalf("catalogue upgrade must preserve suppliers and switches and start empty: %t, %v", valid, err)
	}
	if _, err := db.ExecContext(ctx, `WITH old_brand AS (
		INSERT INTO brands (brand_name) VALUES ('Existing Brand') RETURNING brand_id
	) INSERT INTO products (sku, product_name_english, brand_id, unit_of_measure, unit_selling_price)
	SELECT '000105', 'Existing Product', brand_id, 'piece', 10 FROM old_brand`); err != nil {
		t.Fatal(err)
	}
	m04Brand, err := migrations.Files.ReadFile("00005_brand_translations.sql")
	if err != nil {
		t.Fatal(err)
	}
	files["00005_brand_translations.sql"] = &fstest.MapFile{Data: m04Brand}
	upgrade, err = database.Migrate(ctx, db, files)
	if err != nil || len(upgrade) != 1 {
		t.Fatalf("brand translation upgrade: applied %d, error %v", len(upgrade), err)
	}
	assertVersion(5)
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT FROM products JOIN brands USING (brand_id) WHERE sku = '000105' AND brand_name = 'Existing Brand'
			AND brand_name_sinhala IS NULL AND brand_name_tamil IS NULL
	) AND (SELECT count(*) FROM field_settings) = 170`).Scan(&valid); err != nil || !valid {
		t.Fatalf("brand upgrade must preserve existing labels, links and switches: %t, %v", valid, err)
	}
	receiving, err := migrations.Files.ReadFile("00006_receiving.sql")
	if err != nil {
		t.Fatal(err)
	}
	files["00006_receiving.sql"] = &fstest.MapFile{Data: receiving}
	upgrade, err = database.Migrate(ctx, db, files)
	if err != nil || len(upgrade) != 1 {
		t.Fatalf("M04 to M05 upgrade: applied %d, error %v", len(upgrade), err)
	}
	assertVersion(6)
	for _, name := range []string{"stock_locations", "stock_receipts", "stock_batches", "stock_balances", "stock_movements"} {
		assertTable(name, true)
	}
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT FROM products JOIN brands USING (brand_id) WHERE sku = '000105' AND brand_name = 'Existing Brand'
	) AND (SELECT count(*) FROM stock_locations) = 1
	AND EXISTS (SELECT FROM stock_locations WHERE storage_location_id = '00000000-0000-4000-8000-000000000001'
		AND location_status = 'active')
	AND NOT EXISTS (SELECT FROM stock_balances)
	AND NOT EXISTS (SELECT FROM stock_movements)`).Scan(&valid); err != nil || !valid {
		t.Fatalf("receiving upgrade must preserve catalogue and seed one location without opening facts: %t, %v", valid, err)
	}
	posting, err := migrations.Files.ReadFile("00007_receipt_posting.sql")
	if err != nil {
		t.Fatal(err)
	}
	files["00007_receipt_posting.sql"] = &fstest.MapFile{Data: posting}
	upgrade, err = database.Migrate(ctx, db, files)
	if err != nil || len(upgrade) != 1 {
		t.Fatalf("receipt posting upgrade: applied %d, error %v", len(upgrade), err)
	}
	assertVersion(7)
	assertTable("command_receipts", true)
	assertTable("stock_availability", true)
	if _, err := db.ExecContext(ctx, `INSERT INTO stock_locations (storage_location_id, storage_location_name, location_status)
		VALUES ('00000000-0000-4000-8000-000000000002', 'Existing Room', 'inactive')`); err != nil {
		t.Fatal(err)
	}
	locationNames, err := migrations.Files.ReadFile("00008_stock_location_translations.sql")
	if err != nil {
		t.Fatal(err)
	}
	files["00008_stock_location_translations.sql"] = &fstest.MapFile{Data: locationNames}
	upgrade, err = database.Migrate(ctx, db, files)
	if err != nil || len(upgrade) != 1 {
		t.Fatalf("location translation upgrade: applied %d, error %v", len(upgrade), err)
	}
	assertVersion(8)
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT FROM stock_locations WHERE storage_location_id = '00000000-0000-4000-8000-000000000002'
		AND storage_location_name = 'Existing Room' AND location_status = 'inactive'
		AND storage_location_name_sinhala IS NULL AND storage_location_name_tamil IS NULL
	)`).Scan(&valid); err != nil || !valid {
		t.Fatalf("location translation upgrade must preserve existing names, IDs and status: %t, %v", valid, err)
	}
	const receiptID = "00000000-0000-4000-8000-000000000042"
	if _, err := db.ExecContext(ctx, `INSERT INTO stock_receipts (stock_receipt_id, received_at) VALUES ($1, '2026-12-24T10:00:00+05:30')`, receiptID); err != nil {
		t.Fatal(err)
	}
	history, err := migrations.Files.ReadFile("00009_receipt_history.sql")
	if err != nil {
		t.Fatal(err)
	}
	files["00009_receipt_history.sql"] = &fstest.MapFile{Data: history}
	upgrade, err = database.Migrate(ctx, db, files)
	if err != nil || len(upgrade) != 1 {
		t.Fatalf("receipt history index upgrade: applied %d, error %v", len(upgrade), err)
	}
	assertVersion(9)
	assertTable("stock_receipt_received_at_id_idx", true)
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM stock_receipts WHERE stock_receipt_id = $1 AND received_at = '2026-12-24T10:00:00+05:30')`, receiptID).Scan(&valid); err != nil || !valid {
		t.Fatalf("receipt history upgrade must preserve the posted receipt: %t, %v", valid, err)
	}
	controls, err := migrations.Files.ReadFile("00010_stock_controls.sql")
	if err != nil {
		t.Fatal(err)
	}
	files["00010_stock_controls.sql"] = &fstest.MapFile{Data: controls}
	upgrade, err = database.Migrate(ctx, db, files)
	if err != nil || len(upgrade) != 1 {
		t.Fatalf("stock controls upgrade: applied %d, error %v", len(upgrade), err)
	}
	assertVersion(10)
	assertTable("stock_movement_time_idx", true)
	const existingKey = "00000000-0000-4000-8000-000000000045"
	if _, err := db.ExecContext(ctx, `INSERT INTO command_receipts (operation,request_key,actor_id,request_digest,result_id,completed_at)
		SELECT 'stock_receipt',$1,admin_id,repeat('0',64),$2,now() FROM admin_accounts WHERE username = 'm03.upgrade'`, existingKey, receiptID); err != nil {
		t.Fatal(err)
	}
	salesSQL, err := migrations.Files.ReadFile("00011_sales.sql")
	if err != nil {
		t.Fatal(err)
	}
	files["00011_sales.sql"] = &fstest.MapFile{Data: salesSQL}
	upgrade, err = database.Migrate(ctx, db, files)
	if err != nil || len(upgrade) != 1 {
		t.Fatalf("sales upgrade: applied %d, error %v", len(upgrade), err)
	}
	assertVersion(11)
	for _, name := range []string{"customers", "sales", "sale_items", "sale_payments"} {
		assertTable(name, true)
	}
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM command_receipts WHERE request_key = $1 AND result_id = $2
		AND completed_at IS NOT NULL AND result_payload IS NULL) AND EXISTS (SELECT FROM stock_receipts WHERE stock_receipt_id = $2)`,
		existingKey, receiptID).Scan(&valid); err != nil || !valid {
		t.Fatalf("sales upgrade must preserve prior stock and replay results: %t, %v", valid, err)
	}
	const invoiceID = "00000000-0000-4000-8000-000000000046"
	if _, err := db.ExecContext(ctx, `INSERT INTO sales (transaction_id,invoice_number,transaction_date_and_time,sale_status,payment_status,
		subtotal,item_discount_total,invoice_discount,loyalty_discount,total_discount,taxable_amount,tax_amount,additional_charges,grand_total)
		VALUES ($1,'UPGRADE-0001',now(),'pending','unpaid',100,0,0,0,0,100,0,0,100)`, invoiceID); err != nil {
		t.Fatal(err)
	}
	refundSQL, err := migrations.Files.ReadFile("00012_refunds.sql")
	if err != nil {
		t.Fatal(err)
	}
	files["00012_refunds.sql"] = &fstest.MapFile{Data: refundSQL}
	upgrade, err = database.Migrate(ctx, db, files)
	if err != nil || len(upgrade) != 1 {
		t.Fatalf("refund upgrade: applied %d, error %v", len(upgrade), err)
	}
	assertVersion(12)
	assertTable("refunds", true)
	assertTable("refund_items", true)
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM sales WHERE transaction_id = $1 AND invoice_number = 'UPGRADE-0001'
		AND grand_total = 100)`, invoiceID).Scan(&valid); err != nil || !valid {
		t.Fatalf("refund upgrade must preserve the existing invoice: %t, %v", valid, err)
	}
	seed, err := os.ReadFile("../../fixtures/m11/upgrade-v12.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, string(seed)); err != nil {
		t.Fatalf("prepare sanitized version 12 store: %v", err)
	}
	before := upgradeFacts(t, ctx, db)
	held, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Rollback()
	if _, err := held.ExecContext(ctx, "LOCK TABLE stock_balances IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	bounded := config.Copy()
	bounded.RuntimeParams["lock_timeout"] = "750ms"
	rehearsal := stdlib.OpenDB(*bounded)
	defer rehearsal.Close()
	started := time.Now()
	_, err = database.Migrate(ctx, rehearsal, migrations.Files)
	var lockFailure *pgconn.PgError
	if !errors.As(err, &lockFailure) || lockFailure.Code != "55P03" {
		t.Fatalf("expected migration DDL to time out behind the held stock lock: %v", err)
	}
	t.Logf("held-lock upgrade attempt returned in %s", time.Since(started))
	if err := held.Rollback(); err != nil {
		t.Fatal(err)
	}
	assertVersion(12)
	assertTable("expenses", false)
	assertTable("notifications", false)
	if upgradeFacts(t, ctx, db) != before {
		t.Fatal("failed upgrade changed existing store facts")
	}
	started = time.Now()
	upgrade, err = database.Migrate(ctx, db, migrations.Files)
	if err != nil || len(upgrade) != 1 {
		t.Fatalf("expense and notification upgrade: applied %d, error %v", len(upgrade), err)
	}
	assertVersion(13)
	t.Logf("version 12 to 13 applied in %s with no competing writer", time.Since(started))
	if upgradeFacts(t, ctx, db) != before {
		t.Fatal("upgrade changed sanitized accounts, receipts, stock, invoice, payment, refund or image reference")
	}
	for _, name := range []string{"expenses", "notification_settings", "notifications"} {
		assertTable(name, true)
	}
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM sales WHERE transaction_id=$1 AND grand_total=100)
		AND EXISTS (SELECT FROM stock_receipts WHERE stock_receipt_id=$2)
		AND NOT EXISTS (SELECT FROM notifications)`, invoiceID, receiptID).Scan(&valid); err != nil || !valid {
		t.Fatalf("M09 upgrade must preserve sale and stock facts and leave delivery to the worker: %t, %v", valid, err)
	}
	repeat, err = database.Migrate(ctx, db, migrations.Files)
	if err != nil || len(repeat) != 0 {
		t.Fatalf("repeated M09 upgrade: applied %d, error %v", len(repeat), err)
	}
	t.Log("fresh and repeated migration, failure rollback, and forward upgrade verified")
}

func upgradeFacts(t *testing.T, ctx context.Context, db *sql.DB) string {
	t.Helper()
	var parts []string
	for _, table := range []string{"admin_accounts", "field_settings", "products", "stock_receipts",
		"stock_batches", "stock_balances", "stock_movements", "sales", "sale_items", "sale_payments",
		"refunds", "refund_items", "command_receipts"} {
		parts = append(parts, fmt.Sprintf(`SELECT '%[1]s', coalesce(jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)),'[]')
			FROM %[1]s t`, table))
	}
	var facts string
	query := "SELECT jsonb_object_agg(name, data)::text FROM (" + strings.Join(parts, " UNION ALL ") + ") facts(name,data)"
	if err := db.QueryRowContext(ctx, query).Scan(&facts); err != nil {
		t.Fatal(err)
	}
	return facts
}

func TestReadinessAgainstPostgres(t *testing.T) {
	url := os.Getenv("SUPERPOS_TEST_DATABASE_URL")
	config, err := pgx.ParseConfig(url)
	if url == "" || err != nil || config.Database != "superpos_test" {
		t.Fatal("invalid configuration for the isolated superpos_test database")
	}
	check := func(databaseURL string, wantStatus int, wantBody string) {
		t.Helper()
		probe, err := database.Open(databaseURL)
		if err != nil {
			t.Fatal(err)
		}
		defer probe.Close()
		response := httptest.NewRecorder()
		httpapi.New(probe).ServeHTTP(response, httptest.NewRequest("GET", "/readyz", nil))
		if response.Code != wantStatus || response.Body.String() != wantBody {
			t.Fatalf("got %d %q, want %d %q", response.Code, response.Body, wantStatus, wantBody)
		}
	}
	check(url, http.StatusOK, "{\"status\":\"ok\"}\n")

	// Probe the real server using a missing database and ensure its diagnostic stays private.
	config.Database = "superpos_m01_nonexistent"
	unavailable := stdlib.OpenDB(*config)
	defer unavailable.Close()
	response := httptest.NewRecorder()
	httpapi.New(unavailable).ServeHTTP(response, httptest.NewRequest("GET", "/readyz", nil))
	if response.Code != http.StatusServiceUnavailable || response.Body.String() != "{\"status\":\"unavailable\"}\n" {
		t.Fatalf("unexpected unavailable response: %d %q", response.Code, response.Body)
	}
	t.Log("real readiness and redacted connection failure verified")
}
