//go:build integration

package httpapi_test

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"testing"
	"time"

	"herathsuperpos/backend/internal/identity"
)

func TestReleaseLoad(t *testing.T) {
	run := os.Getenv("SUPERPOS_RELEASE_LOAD")
	if run == "" {
		t.Skip("set SUPERPOS_RELEASE_LOAD=full to run the staging load rehearsal")
	}
	warmup, duration := 30*time.Second, 10*time.Minute
	switch run {
	case "full":
	case "smoke":
		warmup, duration = time.Second, 5*time.Second
	default:
		t.Fatal("SUPERPOS_RELEASE_LOAD must be full or smoke")
	}

	f := testIdentityWithSales(t, map[int64]string{})
	const users = 5
	cookies := make([]*http.Cookie, users)
	for i := range cookies {
		name, password := fmt.Sprintf("load.user%d", i), rand.Text()
		if err := identity.AddAdmin(t.Context(), f.owner, name, "Synthetic Load User", password, i == 0); err != nil {
			t.Fatal(err)
		}
		cookies[i] = f.login(t, name, password, nil).Cookie
	}
	seed, err := os.ReadFile("../../fixtures/m11/load.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.owner.Exec(string(seed)); err != nil {
		t.Fatal(err)
	}

	var products, lines int
	err = f.owner.QueryRow("SELECT (SELECT count(*) FROM products), (SELECT count(*) FROM sale_items)").Scan(&products, &lines)
	if err != nil || products != 10000 || lines != 100000 {
		t.Fatalf("wrong seed scale: products=%d lines=%d error=%v", products, lines, err)
	}
	rows, err := f.owner.Query("SELECT product_id FROM products ORDER BY sku LIMIT 100")
	if err != nil {
		t.Fatal(err)
	}
	baskets := make([][]map[string]string, users)
	for n := 0; rows.Next(); n++ {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		baskets[n/20] = append(baskets[n/20], saleItem(id, "1", "10.00"))
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	ops := []struct {
		name, path string
		target     time.Duration
	}{
		{"exact barcode", "/products?q=%s&limit=20", 300 * time.Millisecond},
		{"multilingual name", "/products?q=%E0%AE%85%E0%AE%B0%E0%AE%BF%E0%AE%9A%E0%AE%BF&limit=20", 300 * time.Millisecond},
		{"filtered inventory", "/inventory?expiry_status=near&limit=20", 2 * time.Second},
		{"filtered sales", "/sales?sale_status=posted&payment_method=cash&limit=20", 2 * time.Second},
		{"dashboard", "/dashboard", 2 * time.Second},
		{"20-line paid sale", "/sales", time.Second},
	}
	type samples struct {
		timings [][]time.Duration
		err     error
	}
	client := f.server.Client()
	client.Timeout = 15 * time.Second
	runUsers := func(window time.Duration) [][]time.Duration {
		deadline := time.Now().Add(window)
		results := make(chan samples, users)
		for user, cookie := range cookies {
			go func() {
				result := samples{timings: make([][]time.Duration, len(ops))}
				defer func() { results <- result }()
				body, err := json.Marshal(saleBody("200.00", baskets[user],
					map[string]string{"payment_method": "cash", "payment_amount": "200.00"}))
				if err != nil {
					result.err = err
					return
				}
				for cycle := 0; time.Now().Before(deadline); cycle++ {
					for i, op := range ops {
						if !time.Now().Before(deadline) {
							return
						}
						method, path, want := http.MethodGet, op.path, http.StatusOK
						var input io.Reader
						if i == 0 {
							path = fmt.Sprintf(path, fmt.Sprintf("000%05d", 1+(cycle*users+user)%products))
						}
						if op.name == "20-line paid sale" {
							method, want, input = http.MethodPost, http.StatusCreated, bytes.NewReader(body)
						}
						req, err := http.NewRequestWithContext(t.Context(), method, f.server.URL+"/api/v1"+path, input)
						if err != nil {
							result.err = err
							return
						}
						req.AddCookie(cookie)
						if input != nil {
							req.Header.Set("Origin", testOrigin)
							req.Header.Set("Content-Type", "application/json")
							req.Header.Set("Idempotency-Key", identity.RequestID())
						}
						start := time.Now()
						response, err := client.Do(req)
						if err != nil {
							result.err = fmt.Errorf("%s: %w", op.name, err)
							return
						}
						data, err := io.ReadAll(response.Body)
						response.Body.Close()
						if err != nil || response.StatusCode != want || !json.Valid(data) ||
							(op.name == "dashboard" && bytes.Contains(data, []byte(`"error":"unavailable"`))) {
							result.err = fmt.Errorf("%s: HTTP %d (request %s), response read error %v",
								op.name, response.StatusCode, response.Header.Get("X-Request-ID"), err)
							return
						}
						result.timings[i] = append(result.timings[i], time.Since(start))
					}
					time.Sleep(min(time.Until(deadline), time.Second))
				}
			}()
		}
		aggregated := make([][]time.Duration, len(ops))
		for range users {
			result := <-results
			if result.err != nil {
				t.Error(result.err)
			}
			for i := range aggregated {
				aggregated[i] = append(aggregated[i], result.timings[i]...)
			}
		}
		if t.Failed() {
			t.FailNow()
		}
		return aggregated
	}
	t.Logf("%d products, %d invoice lines, %d named users, warmup %s, sampling %s", products, lines, users, warmup, duration)
	warmed := runUsers(warmup)
	observed := runUsers(duration)
	for i, op := range ops {
		values := observed[i]
		if len(values) == 0 {
			t.Errorf("%s: no samples", op.name)
			continue
		}
		slices.Sort(values)
		p95 := values[(95*len(values)+99)/100-1]
		t.Logf("%s: n=%d p95=%s max=%s target<%s", op.name, len(values), p95.Round(time.Millisecond), values[len(values)-1].Round(time.Millisecond), op.target)
		if run == "full" && p95 >= op.target {
			t.Errorf("%s exceeded the proposed staging target", op.name)
		}
	}

	salesPosted := len(warmed[len(ops)-1]) + len(observed[len(ops)-1])
	var valid bool
	err = f.owner.QueryRow(`
		WITH ledger AS (
			SELECT product_id, batch_id, storage_location_id, stock_condition, sum(quantity_change) AS amount
			FROM stock_movements GROUP BY 1,2,3,4
		)
		SELECT NOT EXISTS (SELECT FROM ledger FULL JOIN stock_balances USING
			(product_id,batch_id,storage_location_id,stock_condition)
			WHERE amount IS DISTINCT FROM on_hand_quantity)
			AND (SELECT count(*) FROM sales WHERE sale_status='posted' AND payment_status='paid')=5000+$1
			AND (SELECT count(*) FROM sale_items)=100000+20*$1
			AND (SELECT sum(payment_amount) FROM sale_payments WHERE payment_status='confirmed')=1000000+200*$1
			AND (SELECT count(*) FROM command_receipts WHERE operation='post_sale' AND completed_at IS NOT NULL)=$1
	`, salesPosted).Scan(&valid)
	if err != nil || !valid {
		t.Fatalf("load reconciliation failed after %d API sales: %v", salesPosted, err)
	}
	t.Logf("reconciled %d API sales, payments and ledger", salesPosted)
}
