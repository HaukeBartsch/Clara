// Package httpapi assembles the Go API's routing and middleware
// (Technology_Stack_Design.md §4): the administration boundary (service
// token + acting user, §6 of Authentication_Authorization_Design.md), the
// health endpoint, and the mounts for the data API, the administration API,
// and the documentation endpoints.
package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"csms/api/internal/admin"
	"csms/api/internal/audit"
	"csms/api/internal/authz"
	"csms/api/internal/config"
	"csms/api/internal/dataapi"
	"csms/api/internal/db"
	"csms/api/internal/metrics"
)

// NewMux builds the full route table. The administration surface is wrapped
// in the service-token boundary; the data API and health endpoint are public
// (nginx additionally keeps /api/v1/* and /docs off the public network —
// Technology_Stack_Design.md §5). reg instruments every mount but the docs
// endpoints (REQ-API-163); nil leaves the chain exactly as it was.
func NewMux(store *db.Store, cfg *config.Config, aw *audit.Writer, reg *metrics.Registry) http.Handler {
	h, _ := NewMuxWithDeleter(store, cfg, aw, reg)
	return h
}

// NewMuxWithDeleter is NewMux that also returns the administration handler's
// project deleter, whose Run the server starts beside the listener: project
// deletions complete in the background (REQ-EXP-055).
func NewMuxWithDeleter(store *db.Store, cfg *config.Config, aw *audit.Writer, reg *metrics.Registry) (http.Handler, *admin.ProjectDeleter) {
	mux := http.NewServeMux()

	mux.Handle("GET /healthz", metrics.Middleware(reg, metrics.StaticRoute("/healthz"), healthHandler(store)))

	registerDocs(mux)

	data := &dataapi.Handler{Store: store, Cfg: cfg, Limiter: dataapi.NewRateLimiter(), Audit: aw, Metrics: reg}
	mux.Handle("/api/", metrics.Middleware(reg, metrics.StaticRoute("/api/"), rolloverGuard(aw, data)))

	// The administration surface is versioned in its path; a breaking change
	// needs a new major prefix beside /api/v1/ (REQ-API-008).
	adminAPI := admin.New(store, cfg, aw, reg, data.Limiter)
	// Metrics outermost on the administration chain so rate-limit 429s and
	// boundary 401/403 land inside the measured latency (REQ-API-163).
	mux.Handle("/api/v1/", metrics.Middleware(reg, adminRoute(adminAPI.Handler),
		rolloverGuard(aw, rateLimit(store, cfg, data.Limiter,
			structureInvalidation(store, AdminBoundary(adminAPI.Handler, store, cfg, aw))))))

	return mux, adminAPI.Deleter
}

// yearGuard is the part of *audit.Writer the rollover guard uses; a test can
// substitute a failing implementation to check that the request survives it.
type yearGuard interface {
	EnsureYear(context.Context) error
}

// rolloverGuard runs the audit year check (§6.1: "at process startup and on the
// first audit write after a calendar-year change") before the request reaches any
// handler, which is what puts it outside every transaction the handler opens.
// That placement is the whole point: on MariaDB the check is
// `ALTER TABLE … ADD PARTITION`, and DDL commits implicitly — issued from inside
// an audited operation it would end that operation's transaction midway and
// break REQ-AUD-003, the guarantee the audit writer exists to give. A running
// process therefore provisions the new year on its first request of that year,
// and a write never has to.
//
// The check is an atomic comparison against the writer's year latch (§6.1), so
// per-request cost is a clock read. A failed check never fails the request:
// reads of earlier years work without it, and only a write of the unprovisioned
// year can fail — which reports itself at the INSERT, naming the rollover. The
// latch stays unset on failure, so the next request tries again; repeated
// failures are reported once each rather than per request (reportedOnce), since
// a stall that outlives one attempt outlives thousands of requests.
func rolloverGuard(g yearGuard, next http.Handler) http.Handler {
	if g == nil {
		return next
	}
	var lastReported atomic.Pointer[string]
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := g.EnsureYear(r.Context()); err != nil {
			if msg := err.Error(); !sameAs(&lastReported, msg) {
				slog.Error("audit year rollover failed; serving the request anyway", "err", err)
			}
		}
		next.ServeHTTP(w, r)
	})
}

// sameAs reports whether msg is the failure already reported, recording it if
// not. Only the error path touches this, so the hot path stays a clock read.
func sameAs(seen *atomic.Pointer[string], msg string) bool {
	if p := seen.Load(); p != nil && *p == msg {
		return true
	}
	seen.Store(&msg)
	return false
}

// adminRoute resolves the low-cardinality label for an administration request
// from the admin mux's own registered patterns (REQ-API-163): mux.Handler(r)
// reports the matched pattern — including its method token, e.g.
// "GET /api/v1/projects/{id}" — without invoking it, and "" when nothing
// matches (unknown path or wrong method), which observes as "unmatched". The
// resolver is a pure lookup on the server's own table, so concrete path
// values never mint a label; metrics.Middleware strips the method token.
func adminRoute(mux *http.ServeMux) func(*http.Request) string {
	return func(r *http.Request) string {
		_, pattern := mux.Handler(r)
		return pattern
	}
}

// structurePaths are the administration prefixes whose writes can change a
// project's structure (arms, events, instruments, fields, and the
// instrument-event mapping): the designer flows in admin/structure.go and
// admin/staged_apply.go write those tables with raw SQL inside their own
// transactions, where the db.Store bump hooks do not reach. A successful
// (status < 400) non-GET under one of these prefixes therefore bumps the
// store's structure generation and invalidates the data API's dictionary
// cache (db.Store.StructureGeneration). Writes that merely live under the
// prefix without touching structure only cost one dictionary reload.
var structurePaths = []string{"/api/v1/projects", "/api/v1/arms/", "/api/v1/events/"}

func structureInvalidation(store *db.Store, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || !isStructurePath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		rw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		if rw.status < 400 {
			store.BumpStructureCache()
		}
	})
}

func isStructurePath(p string) bool {
	for _, pre := range structurePaths {
		if strings.HasPrefix(p, pre) {
			return true
		}
	}
	return false
}

// statusWriter records the response code so the invalidation bump can check
// it; Flush and the optional interfaces pass through for streamed answers.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// rateLimit enforces the per-source-IP budget on the administration surface
// (REQ-API-038/111/112/113): the enable flag and thresholds come from the
// system settings, read per request, and an over-budget IP is blocked for the
// configured period. The data API applies the same limiter inside its handler,
// where the requested error format is known (§3.9).
//
// The authentication endpoints ignore the opt-in flag and are always limited
// (security finding F1): a default-off setting must not leave login,
// verify-password and the password-reset flow open to unlimited guessing.
func rateLimit(store *db.Store, cfg *config.Config, l *dataapi.RateLimiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enabled, lim := dataapi.RateLimitSettings(r.Context(), store)
		if enabled || strings.HasPrefix(r.URL.Path, "/api/v1/auth/") {
			ok, retryAfter := l.Allow(dataapi.SourceIP(cfg, r), lim, time.Now())
			if !ok {
				dataapi.SetRetryAfter(w, retryAfter)
				admin.APIError(w, http.StatusTooManyRequests, "rate_limited", "Rate limit exceeded")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// preAuthPaths are the administration endpoints exempt from
// X-Internal-User-Id: login (Authentication_Authorization_Design.md §2.3),
// the three Sequence H pre-authentication password endpoints (§2.8,
// DEV-API-16), the OIDC authorization initiation endpoint (Sequence A),
// and the side-effect-free verify step of the named-source credential race
// (§2.9, REQ-API-123 — DEV-API-17). They still require a valid service
// token; the credential rides in the request body.
const loginPath = "/api/v1/auth/login"

var preAuthPaths = map[string]bool{
	"/api/v1/auth/login":           true,
	"/api/v1/auth/verify-password": true,
	"/api/v1/auth/oauth/start":     true,
	// An interrupted provider sign-in has no CLARA user; its retry first signs the
	// browser out at the provider (REQ-API-192). The answer is an address, nothing more.
	"/api/v1/auth/oauth/retry-end-session": true,
	"/api/v1/auth/password-reset/request":  true,
	"/api/v1/auth/password-reset/complete": true,
	"/api/v1/auth/invite/complete":         true,
	// Sequence K (Authentication_Authorization_Design.md §2.13, DEV-API-44): a
	// registered client's server redeems a code and checks its grant. No CLARA user
	// acts — the client authenticates itself with its id and secret in the body.
	"/api/v1/sso/token": true,
	"/api/v1/sso/check": true,
	// Sequence L2 (Authentication_Authorization_Design.md §2.14, DEV-API-46): the provider's
	// back-channel logout, relayed by the web layer. No CLARA user acts — the account is not
	// known until the provider-signed logout token in the body is verified, and naming one
	// in a header would let the caller choose whose sessions end.
	"/api/v1/auth/oauth/backchannel-logout": true,
}

// AdminBoundary enforces the internal trust boundary on /api/v1/*
// (REQ-API-041, REQ-AUTH-011…013): a valid X-Internal-Service-Token
// (constant-time compare, never logged) and — except for the pre-auth
// endpoints — an active acting user from the authoritative
// X-Internal-User-Id header. A call made for an established PHP session also
// carries X-Internal-Session-Epoch, which must equal the account's current
// session epoch; anything else means the session was ended since PHP opened
// it (REQ-AUTH-074, REQ-API-147). Rejections are audit-logged as
// admin_rejected (REQ-AUD-008).
func AdminBoundary(next http.Handler, store *db.Store, cfg *config.Config, aw *audit.Writer) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		presented := r.Header.Get("X-Internal-Service-Token")
		if subtle.ConstantTimeCompare([]byte(presented), []byte(cfg.InternalServiceToken)) != 1 {
			rejectAdmin(w, r, aw, "service_token_invalid")
			return
		}
		if preAuthPaths[r.URL.Path] {
			next.ServeHTTP(w, r) // service token only; the credential rides in the body
			return
		}

		raw := r.Header.Get("X-Internal-User-Id")
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			rejectAdmin(w, r, aw, "user_unknown")
			return
		}
		u, err := store.GetUser(r.Context(), id)
		if err != nil || u == nil {
			rejectAdmin(w, r, aw, "user_unknown")
			return
		}
		state, err := authz.CheckActive(r.Context(), store, aw, cfg, u, time.Now())
		if err != nil {
			internalError(w)
			return
		}
		if state != authz.Active {
			rejectAdmin(w, r, aw, "user_disabled")
			return
		}
		// The header is absent on the calls no session stands behind — the
		// two-factor enrollment wizard's pending identity (§2.7) — and from a
		// web layer older than the check; present, it must match exactly, and
		// a value that is not a number cannot match anything.
		if raw, present := r.Header["X-Internal-Session-Epoch"]; present {
			epoch, err := strconv.ParseInt(raw[0], 10, 64)
			if err != nil || epoch != u.SessionEpoch {
				rejectAdmin(w, r, aw, "session_revoked")
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(authz.WithActor(r.Context(), u)))
	})
}

// rejectAdmin answers 401 or 403 in the §4.2 shape and writes the
// admin_rejected audit entry (reason vocabulary per Audit §3.1).
func rejectAdmin(w http.ResponseWriter, r *http.Request, aw *audit.Writer, reason string) {
	code := "forbidden"
	status := http.StatusForbidden
	switch reason {
	case "service_token_invalid":
		code = "service_token_invalid"
		status = http.StatusUnauthorized
	case "session_revoked":
		// Not a permission answer: the session's credential is gone, and PHP
		// ends the session on this code (User_Interface_Design.md §3.4).
		code = "session_revoked"
		status = http.StatusUnauthorized
	}
	admin.APIError(w, status, code, r.URL.Path)
	_ = aw.Insert(r.Context(), audit.Entry{
		EventType: audit.AdminRejected,
		Source:    audit.SourceUI,
		Details: map[string]string{
			"path":   r.Method + " " + r.URL.Path,
			"reason": reason,
		},
	})
}

func internalError(w http.ResponseWriter) {
	admin.APIError(w, http.StatusInternalServerError, "internal", "internal error")
}

// healthHandler reports liveness plus a bounded database check
// (REQ-API-003): 200 {"status":"ok","db":"ok"}, or 503 degraded.
func healthHandler(store *db.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dbStatus := "ok"
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := store.DB.PingContext(ctx); err != nil {
			dbStatus = "error"
		}
		code := http.StatusOK
		body := map[string]string{"status": "ok", "db": dbStatus}
		if dbStatus != "ok" {
			code = http.StatusServiceUnavailable
			body["status"] = "degraded"
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
	}
}
