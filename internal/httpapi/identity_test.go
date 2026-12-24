package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestApplicationOrigin(t *testing.T) {
	for _, tc := range []struct {
		origin   string
		local    bool
		accepted bool
	}{
		{"https://shop.example.invalid", false, true},
		{"http://127.0.0.1:4200", true, true},
		{"http://[::1]:4200", true, true},
		{"http://localhost:4200", true, true},
		{"http://127.0.0.1:4200", false, false},
		{"http://192.168.1.1:4200", true, false},
		{"https://shop.example.invalid/path", false, false},
		{"https://shop.example.invalid?query=true", false, false},
		{"https://shop.example.invalid#fragment", false, false},
		{"https://user@shop.example.invalid", false, false},
		{"null", false, false},
	} {
		if got := ValidateOrigin(tc.origin, tc.local) == nil; got != tc.accepted {
			t.Errorf("origin %q with local=%t: accepted=%t", tc.origin, tc.local, got)
		}
	}
}

func TestIdentityJSONShape(t *testing.T) {
	for _, tc := range []struct {
		name   string
		body   string
		accept bool
	}{
		{"valid", `{"full_name":"Example Name"}`, true},
		{"duplicate", `{"full_name":"One","full_name":"Two"}`, false},
		{"unknown", `{"password_hash":"example"}`, false},
		{"case mismatch", `{"Full_Name":"Example Name"}`, false},
		{"null", `{"full_name":null}`, false},
		{"wrong type", `{"full_name":18}`, false},
		{"extra object", `{"full_name":"Example Name"} {}`, false},
		{"truncated", `{"full_name":"Example Name"`, false},
		{"large", `{"full_name":"` + strings.Repeat("a", 8192) + `"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPatch, "/api/v1/me", strings.NewReader(tc.body))
			request.Header.Set("Content-Type", "application/json")
			fields, err := readObject(httptest.NewRecorder(), request, "full_name")
			if tc.accept {
				if err != nil || fields["full_name"] == nil || *fields["full_name"] != "Example Name" {
					t.Fatal("valid identity field did not decode")
				}
			} else if !errors.Is(err, errRequest) {
				t.Fatalf("want invalid request, got %v", err)
			}
		})
	}
}
