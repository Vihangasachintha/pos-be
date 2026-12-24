package httpapi

import (
	"context"
	"io"
	"net/http"
	"time"
)

type databaseProbe interface {
	PingContext(context.Context) error
}

func New(db databaseProbe) http.Handler {
	return newMux(db)
}

func newMux(db databaseProbe) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeStatus(w, http.StatusOK, "{\"status\":\"ok\"}\n")
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := db.PingContext(ctx); err != nil {
			writeStatus(w, http.StatusServiceUnavailable, "{\"status\":\"unavailable\"}\n")
			return
		}
		writeStatus(w, http.StatusOK, "{\"status\":\"ok\"}\n")
	})
	return mux
}

func writeStatus(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}
