package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/clientip"
)

// logInfo is filled in by the route wrapper and the authenticator so the
// outer logger knows the matched pattern and the principal.
type logInfo struct {
	pattern string
	user    string
}

type logKey struct{}

type requestIDKey struct{}

func logInfoFrom(ctx context.Context) *logInfo {
	li, _ := ctx.Value(logKey{}).(*logInfo)
	return li
}

// SetLogPattern names the route in the request log for handlers that are
// not on a Router (the internal listener).
func SetLogPattern(r *http.Request, pattern string) {
	if li := logInfoFrom(r.Context()); li != nil {
		li.pattern = pattern
	}
}

// RequestID returns the id the logging middleware gave the request, or "".
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

func newRequestID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// statusWriter records status and size. Unwrap lets http.ResponseController
// reach the underlying writer (Flush, Hijack for WebSocket upgrades, deadlines).
type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (s *statusWriter) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(b)
	s.bytes += int64(n)
	return n, err
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// Logging logs one line per request: request id, method, route pattern,
// status, size, duration, client address and user id. The path, query
// string, headers and cookies are never logged: the route pattern names
// the page, and a URL may carry a token (/setup?token=, /ws/{id}?t=).
func Logging(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			li := &logInfo{}
			id := newRequestID()
			w.Header().Set("X-Request-Id", id)
			sw := &statusWriter{ResponseWriter: w}
			r = r.WithContext(context.WithValue(context.WithValue(r.Context(), logKey{}, li), requestIDKey{}, id))
			next.ServeHTTP(sw, r)
			if sw.status == 0 {
				sw.status = http.StatusOK
			}
			route := li.pattern
			if route == "" {
				route = "unmatched"
			}
			attrs := []slog.Attr{
				slog.String("request_id", id),
				slog.String("method", r.Method),
				slog.String("route", route),
				slog.Int("status", sw.status),
				slog.Int64("bytes", sw.bytes),
				slog.Int64("ms", time.Since(start).Milliseconds()),
				slog.String("ip", clientip.From(r.Context()).String()),
			}
			if li.user != "" {
				attrs = append(attrs, slog.String("user", li.user))
			}
			level := slog.LevelInfo
			if sw.status >= 500 {
				level = slog.LevelError
			}
			log.LogAttrs(r.Context(), level, "request", attrs...)
		})
	}
}

// Recover turns a panic into a 500 and logs the stack.
func Recover(log *slog.Logger, errs *ErrorPages) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if v := recover(); v != nil {
					if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
						panic(v)
					}
					log.ErrorContext(r.Context(), "panic", "err", v, "stack", string(debug.Stack()))
					errs.Error(w, r, http.StatusInternalServerError, "Something went wrong.")
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// SecurityHeaders sets headers common to every response. The CSP is set by
// the router.
func SecurityHeaders(secure bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
			if secure {
				h.Set("Strict-Transport-Security", "max-age=31536000")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Authenticate refuses cross-origin unsafe requests (CSRF:
// http.CrossOriginProtection on every POST, PUT and DELETE), then resolves
// the session principal.
func Authenticate(a auth.Authenticator, cop *http.CrossOriginProtection, errs *ErrorPages, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := cop.Check(r); err != nil {
				errs.Error(w, r, http.StatusForbidden, "Cross-origin request refused.")
				return
			}
			p, err := a.Authenticate(r)
			if err != nil {
				log.ErrorContext(r.Context(), "authenticate", "err", err)
				p = nil // a failed lookup is anonymous, never an error page
			}
			if p != nil {
				if li := logInfoFrom(r.Context()); li != nil {
					li.user = p.UserID
				}
				r = r.WithContext(auth.WithPrincipal(r.Context(), p))
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Chain applies middleware so the first listed runs outermost.
func Chain(h http.Handler, mw ...func(http.Handler) http.Handler) http.Handler {
	for i := len(mw) - 1; i >= 0; i-- {
		h = mw[i](h)
	}
	return h
}
