// Package api is the HTTP surface of the booking service.
//
// Every handler is thin: parse, validate, call one store method, map the
// outcome to a status code. No handler opens a transaction, because the only
// multi-statement atomic unit this service needs lives in the store.
package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Helixzhang/pgd1/backend/internal/store"
)

// maxSafeInt is the largest integer the D1 JSON bridge carries exactly. A
// millisecond timestamp is nowhere near it, but the check makes the limit
// explicit instead of assumed.
const maxSafeInt = 1<<53 - 1

// Config is everything the handlers need.
type Config struct {
	Store *store.Store
	// Tokens maps the hex SHA-256 of an app token to a user id.
	Tokens map[string]string
	// Location is the wall-clock zone the slot grid is expressed in.
	Location *time.Location
	// Slots are [SlotOpenHour, SlotCloseHour) local time, SlotMinutes long.
	SlotOpenHour  int
	SlotCloseHour int
	SlotMinutes   int
	// BookWindowDays bounds how far ahead a client may book.
	BookWindowDays int
	// RequestTimeout bounds one request's wait on the backend, so a wedged
	// driver call becomes a 5xx inside the server's write timeout instead of
	// holding the connection open.
	RequestTimeout time.Duration
	// Now is injectable; it defaults to time.Now.
	Now func() time.Time
	Log *slog.Logger
}

type handler struct {
	cfg Config
	log *slog.Logger
}

// New builds the router.
func New(cfg Config) http.Handler {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Location == nil {
		cfg.Location = time.FixedZone("CST", 8*3600)
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 10 * time.Second
	}
	h := &handler{cfg: cfg, log: cfg.Log}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("GET /readyz", h.readyz)
	mux.Handle("GET /v1/lawyers", h.auth(h.listLawyers))
	mux.Handle("GET /v1/slots", h.auth(h.listSlots))
	mux.Handle("GET /v1/slots/summary", h.auth(h.slotSummary))
	mux.Handle("GET /v1/appointments", h.auth(h.listAppointments))
	mux.Handle("POST /v1/appointments", h.auth(h.book))
	mux.Handle("POST /v1/appointments/{id}/cancel", h.auth(h.cancelAppointment))
	return h.logRequests(h.withTimeout(cfg.RequestTimeout, mux))
}

// TokensFromEnv parses "token:user,token2:user2".
//
// In production the mini-program exchanges its WeChat login code for a session
// token and binds it to the same user id; this static map is the seam where that
// swap happens, which keeps the rest of the service free of WeChat specifics.
func TokensFromEnv(spec string) (map[string]string, error) {
	out := make(map[string]string, 4)
	for _, pair := range strings.Split(spec, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		token, user, ok := strings.Cut(pair, ":")
		if !ok || token == "" || user == "" {
			return nil, fmt.Errorf("api: APP_TOKENS entry %q is not token:user", pair)
		}
		out[hashToken(token)] = user
	}
	if len(out) == 0 {
		return nil, errors.New("api: APP_TOKENS is empty")
	}
	return out, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// --- context -----------------------------------------------------------

type ctxKey int

const ctxUser ctxKey = iota

func userFrom(ctx context.Context) string {
	user, _ := ctx.Value(ctxUser).(string)
	return user
}

// --- middleware --------------------------------------------------------

func bearer(header string) (string, bool) {
	const prefix = "Bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	token := strings.TrimSpace(header[len(prefix):])
	return token, token != ""
}

func (h *handler) auth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearer(r.Header.Get("Authorization"))
		if !ok {
			fail(w, http.StatusUnauthorized, "UNAUTHORIZED", "缺少 Bearer token")
			return
		}
		user, ok := h.cfg.Tokens[hashToken(token)]
		if !ok {
			fail(w, http.StatusUnauthorized, "UNAUTHORIZED", "token 无效")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxUser, user)))
	})
}

// statusRecorder keeps the status code for the access log.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// withTimeout gives every handler a bounded context. The store passes it to the
// driver, so an unresponsive database surfaces as a timeout error and a 5xx,
// not as a request that never returns.
func (h *handler) withTimeout(d time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), d)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (h *handler) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			h.log.Info("request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", rec.status,
				"ms", time.Since(start).Milliseconds(),
				"user", userFrom(r.Context()),
			)
		}()
		next.ServeHTTP(rec, r)
	})
}

// --- responses ---------------------------------------------------------

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type envelope struct {
	OK    bool      `json:"ok"`
	Data  any       `json:"data,omitempty"`
	Error *apiError `json:"error,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		slog.Error("write response", "err", err)
	}
}

func ok(w http.ResponseWriter, status int, data any) {
	writeJSON(w, status, envelope{OK: true, Data: data})
}

func fail(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, envelope{OK: false, Error: &apiError{Code: code, Message: message}})
}

// decodeJSON reads a JSON body with a size cap and unknown fields rejected, so a
// client typo surfaces as a 400 instead of a silently ignored field.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		fail(w, http.StatusBadRequest, "INVALID_JSON", "请求体解析失败: "+err.Error())
		return false
	}
	return true
}

// --- system endpoints --------------------------------------------------

func (h *handler) healthz(w http.ResponseWriter, r *http.Request) {
	ok(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (h *handler) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if err := h.cfg.Store.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, envelope{
			OK:    false,
			Error: &apiError{Code: "DB_UNAVAILABLE", Message: err.Error()},
		})
		return
	}
	ok(w, http.StatusOK, map[string]any{"status": "ready", "backend": h.cfg.Store.Backend()})
}
