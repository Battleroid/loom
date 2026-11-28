package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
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

// Authenticate resolves who a request acts as.
//
// A request with an Authorization: Bearer header is an API key request
// (docs/api.md). It is checked by bearer (nil: every bearer is refused)
// and nothing else: it must carry no cookies at all (400 otherwise: a
// cookie and a key together are ambiguous, and a script that sends the
// browser's cookies is not the cookie-less client a key is for), a bad
// key is 401 with WWW-Authenticate and never falls back to anything, and a
// limit is 429 with Retry-After. Because it carries no cookies it is not
// ambient, so it skips the cross-origin check. The router then lets the
// key reach only web.Scope routes.
//
// Every other request (other Authorization schemes are ignored, as a
// proxy in front may use Basic) has cross-origin unsafe requests refused
// (CSRF: http.CrossOriginProtection on every POST, PUT and DELETE), then
// resolves the session principal.
func Authenticate(a auth.Authenticator, bearer auth.BearerVerifier, cop *http.CrossOriginProtection, errs *ErrorPages, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if token, ok := bearerToken(r); ok {
				p := authenticateBearer(w, r, token, bearer, errs, log)
				if p == nil {
					return
				}
				if li := logInfoFrom(r.Context()); li != nil {
					li.user = p.UserID
				}
				next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
				return
			}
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

// bearerToken returns the token of a Bearer Authorization header. ok is
// true whenever any Authorization header uses the Bearer scheme, even a
// malformed one (an empty token, or several headers), so that it is
// refused rather than taken for a cookie request.
func bearerToken(r *http.Request) (token string, ok bool) {
	hs := r.Header.Values("Authorization")
	for _, h := range hs {
		scheme, rest, _ := strings.Cut(strings.TrimSpace(h), " ")
		if strings.EqualFold(scheme, "Bearer") {
			ok = true
			token = strings.TrimSpace(rest)
		}
	}
	if ok && len(hs) != 1 {
		return "", true
	}
	return token, ok
}

// authenticateBearer answers a bearer request that fails and returns nil,
// or returns the key's principal.
func authenticateBearer(w http.ResponseWriter, r *http.Request, token string, bearer auth.BearerVerifier, errs *ErrorPages, log *slog.Logger) *auth.Principal {
	w.Header().Set("Cache-Control", "no-store")
	if len(r.Header.Values("Cookie")) > 0 {
		errs.Error(w, r, http.StatusBadRequest, "Send an API key or cookies, not both.")
		return nil
	}
	unauthorized := func() {
		w.Header().Set("WWW-Authenticate", `Bearer realm="loom"`)
		errs.Error(w, r, http.StatusUnauthorized, "Invalid API key.")
	}
	if token == "" || bearer == nil {
		unauthorized()
		return nil
	}
	p, err := bearer.VerifyBearer(r, token)
	var rl *auth.RateLimitError
	switch {
	case errors.As(err, &rl):
		w.Header().Set("Retry-After", strconv.Itoa(int(rl.Wait/time.Second)+1))
		msg := "Too many requests with this key. Slow down and try again."
		if rl.BadTokens {
			msg = "Too many invalid API keys from this address. Try again later."
		}
		errs.Error(w, r, http.StatusTooManyRequests, msg)
		return nil
	case err != nil && !errors.Is(err, auth.ErrInvalidCredentials):
		log.ErrorContext(r.Context(), "verify bearer", "err", err)
		unauthorized()
		return nil
	case err != nil, p == nil || !p.ViaKey():
		unauthorized()
		return nil
	}
	return p
}

// Chain applies middleware so the first listed runs outermost.
func Chain(h http.Handler, mw ...func(http.Handler) http.Handler) http.Handler {
	for i := len(mw) - 1; i >= 0; i-- {
		h = mw[i](h)
	}
	return h
}
