package httpapi

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
)

type probeFunc func(context.Context) error

func (probe probeFunc) PingContext(ctx context.Context) error { return probe(ctx) }

func TestHealth(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, body string
		status                   int
		expectProbe, failure     bool
	}{
		{"live without database", "GET", "/healthz", "{\"status\":\"ok\"}\n", 200, false, true},
		{"database ready", "GET", "/readyz", "{\"status\":\"ok\"}\n", 200, true, false},
		{"redacted failure", "GET", "/readyz", "{\"status\":\"unavailable\"}\n", 503, true, true},
		{"unsupported method", "POST", "/readyz", "", 405, false, false},
		{"draft sale unavailable", "POST", "/api/v1/sales", "", 404, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probed := false
			handler := New(probeFunc(func(ctx context.Context) error {
				probed = true
				if _, ok := ctx.Deadline(); !ok {
					t.Error("missing database probe deadline")
				}
				if tc.failure {
					return errors.New("synthetic internal database detail")
				}
				return nil
			}))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, nil))
			if response.Code != tc.status || probed != tc.expectProbe {
				t.Fatalf("status %d, database probed %t", response.Code, probed)
			}
			if tc.body != "" && (response.Body.String() != tc.body ||
				response.Header().Get("Content-Type") != "application/json" ||
				response.Header().Get("Cache-Control") != "no-store") {
				t.Errorf("unexpected health response: %v %q", response.Header(), response.Body)
			}
		})
	}
}
