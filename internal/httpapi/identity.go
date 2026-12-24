package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"herathsuperpos/backend/internal/identity"
)

type identityRoutes struct {
	service *identity.Service
	origin  string
	secure  bool
}

func ValidateOrigin(origin string, allowLocalHTTP bool) error {
	raw, err := url.Parse(origin)
	if err != nil || raw.Hostname() == "" || origin != raw.Scheme+"://"+raw.Host || raw.User != nil {
		return errors.New("SUPERPOS_APP_ORIGIN must be one exact origin, without a path")
	}
	if raw.Scheme == "https" {
		return nil
	}
	host := raw.Hostname()
	if raw.Scheme == "http" && allowLocalHTTP &&
		(host == "localhost" || net.ParseIP(host).IsLoopback()) {
		return nil
	}
	return errors.New("SUPERPOS_APP_ORIGIN requires HTTPS, except for explicitly enabled loopback development")
}

func NewWithIdentity(db databaseProbe, service *identity.Service, origin string) http.Handler {
	mux := newMux(db)
	api := identityRoutes{service: service, origin: origin, secure: strings.HasPrefix(origin, "https://")}
	mux.HandleFunc("POST /api/v1/sessions", api.route(api.signIn))
	mux.HandleFunc("DELETE /api/v1/sessions/current", api.route(api.signOut))
	mux.HandleFunc("GET /api/v1/me", api.route(api.getProfile))
	mux.HandleFunc("PATCH /api/v1/me", api.route(api.updateProfile))
	return mux
}

type identityHandler func(http.ResponseWriter, *http.Request, string) error

func (api identityRoutes) route(next identityHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		r = r.WithContext(ctx)
		id := identity.RequestID()
		w.Header().Set("X-Request-ID", id)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		origins := r.Header.Values("Origin")
		isRead := r.Method == http.MethodGet || r.Method == http.MethodHead
		if (!isRead || len(origins) != 0) && (len(origins) != 1 || origins[0] != api.origin) {
			if err := api.service.Deny(r.Context(), id, "origin_denied"); err != nil {
				writeIdentityError(w, id, err)
				return
			}
			writeJSON(w, http.StatusForbidden, errorBody{Code: "request_forbidden", RequestID: id})
			return
		}
		if err := next(w, r, id); err != nil {
			writeIdentityError(w, id, err)
		}
	}
}

func (api identityRoutes) cookieName() string {
	if api.secure {
		return "__Host-superpos_session"
	}
	return "superpos_session"
}

func (api identityRoutes) token(r *http.Request) string {
	cookie, err := r.Cookie(api.cookieName())
	if err != nil {
		return ""
	}
	return cookie.Value
}

func (api identityRoutes) cookie(w http.ResponseWriter, token string, profile identity.Profile) {
	cookie := &http.Cookie{
		Name: api.cookieName(), Value: token, Path: "/", HttpOnly: true,
		Secure: api.secure, SameSite: http.SameSiteStrictMode, Expires: profile.SessionExpiresAt,
	}
	if token == "" {
		cookie.MaxAge = -1
	}
	http.SetCookie(w, cookie)
}

func (api identityRoutes) signIn(w http.ResponseWriter, r *http.Request, id string) error {
	data, err := readObject(w, r, "username", "password")
	if err != nil || data["username"] == nil || data["password"] == nil {
		return errRequest
	}
	username, password := *data["username"], *data["password"]
	if username == "" || password == "" || utf8.RuneCountInString(username) > 128 || utf8.RuneCountInString(password) > 256 {
		return errRequest
	}
	profile, token, err := api.service.SignIn(r.Context(), identity.SignIn{Username: username, Password: password}, api.token(r), id)
	if err != nil {
		return err
	}
	api.cookie(w, token, profile)
	writeJSON(w, http.StatusCreated, profile)
	return nil
}

func (api identityRoutes) signOut(w http.ResponseWriter, r *http.Request, id string) error {
	err := api.service.SignOut(r.Context(), api.token(r), id)
	if err == nil || errors.Is(err, identity.ErrSession) {
		api.cookie(w, "", identity.Profile{})
	}
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (api identityRoutes) getProfile(w http.ResponseWriter, r *http.Request, id string) error {
	profile, err := api.service.Profile(r.Context(), api.token(r), id)
	if err != nil {
		// A delayed denial for an old token must not clear a cookie just rotated in another tab.
		return err
	}
	writeJSON(w, http.StatusOK, profile)
	return nil
}

func (api identityRoutes) updateProfile(w http.ResponseWriter, r *http.Request, id string) error {
	data, err := readObject(w, r, "full_name", "email_address", "phone_number", "preferred_language",
		"current_password", "new_password")
	if err != nil {
		return err
	}
	patch := identity.ProfilePatch{
		FullName: data["full_name"], EmailAddress: data["email_address"], PhoneNumber: data["phone_number"],
		Language: data["preferred_language"], CurrentPassword: data["current_password"], NewPassword: data["new_password"],
	}
	if !patch.HasChanges() {
		return errRequest
	}
	profile, replacement, err := api.service.Update(r.Context(), api.token(r), id, patch)
	if err != nil {
		return err
	}
	if replacement != "" {
		api.cookie(w, replacement, profile)
	}
	writeJSON(w, http.StatusOK, profile)
	return nil
}

var errRequest = errors.New("invalid JSON request")

func readObject(w http.ResponseWriter, r *http.Request, allowed ...string) (map[string]*string, error) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return nil, errRequest
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil || !utf8.Valid(body) {
		return nil, errRequest
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	first, err := decoder.Token()
	if err != nil || first != json.Delim('{') {
		return nil, errRequest
	}
	fields := make(map[string]*string)
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, errRequest
		}
		name, ok := key.(string)
		if !ok || fields[name] != nil {
			return nil, errRequest
		}
		var recognized bool
		for _, field := range allowed {
			if field == name {
				recognized = true
				break
			}
		}
		var value *string
		if !recognized || decoder.Decode(&value) != nil || value == nil {
			return nil, errRequest
		}
		fields[name] = value
	}
	if _, err = decoder.Token(); err != nil {
		return nil, errRequest
	}
	if _, err = decoder.Token(); err != io.EOF {
		return nil, errRequest
	}
	return fields, nil
}

type errorBody struct {
	Code      string `json:"code"`
	RequestID string `json:"request_id"`
	Field     string `json:"field,omitempty"`
}

func writeIdentityError(w http.ResponseWriter, id string, err error) {
	status := http.StatusServiceUnavailable
	body := errorBody{Code: "unavailable", RequestID: id}
	var field identity.FieldError
	switch {
	case errors.Is(err, errRequest):
		status, body.Code = http.StatusBadRequest, "invalid_request"
	case errors.Is(err, identity.ErrCredentials):
		status, body.Code = http.StatusUnauthorized, "invalid_credentials"
	case errors.Is(err, identity.ErrSession):
		status, body.Code = http.StatusUnauthorized, "authentication_required"
	case errors.Is(err, identity.ErrReauthenticate):
		status, body.Code = http.StatusForbidden, "reauthentication_required"
	case errors.Is(err, identity.ErrRate):
		status, body.Code = http.StatusTooManyRequests, "too_many_attempts"
		w.Header().Set("Retry-After", strconv.Itoa(int(identity.RateWindow.Seconds())))
	case errors.As(err, &field):
		status, body.Code, body.Field = http.StatusUnprocessableEntity, "invalid_field", string(field)
	default:
		if !errors.Is(err, context.Canceled) {
			slog.Warn("identity operation unavailable", "request_id", id)
		}
	}
	writeJSON(w, status, body)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
