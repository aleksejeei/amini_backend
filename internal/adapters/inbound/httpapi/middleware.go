package httpapi

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"amini/internal/application"
	"amini/internal/domain"

	"github.com/google/uuid"
)

type requestIDContextKey struct{}
type authContextKey struct{}

func bearerToken(r *http.Request) string {
	header := r.Header.Get("Authorization")
	if header == "" {
		return ""
	}
	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return strings.TrimSpace(parts[1])
}

func (s *Server) requestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := strings.TrimSpace(r.Header.Get("X-Request-Id"))
		if !validRequestID(requestID) {
			requestID = uuid.NewString()
		}
		w.Header().Set("X-Request-Id", requestID)
		ctx := context.WithValue(r.Context(), requestIDContextKey{}, requestID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func validRequestID(value string) bool {
	if len(value) < 8 || len(value) > 80 {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

func requestIDFromContext(ctx context.Context) string {
	requestID, _ := ctx.Value(requestIDContextKey{}).(string)
	return requestID
}

type statusResponseWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusResponseWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusResponseWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}

func (w *statusResponseWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *statusResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("response writer does not support hijacking")
	}
	return hijacker.Hijack()
}

func (s *Server) metricsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.config.Metrics == nil {
			next.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/ws" {
			next.ServeHTTP(w, r)
			return
		}
		started := time.Now()
		recorder := &statusResponseWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		s.config.Metrics.ObserveHTTP(r.Method, status, time.Since(started))
	})
}

func (s *Server) rateLimitMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.config.HTTPRateLimit <= 0 {
			next.ServeHTTP(w, r)
			return
		}
		window := s.config.HTTPRateWindow
		if window <= 0 {
			window = time.Minute
		}
		allowed, retryAfter := s.httpLimiter.allow("http:"+clientIP(r, s.config.TrustProxyHeaders), s.config.HTTPRateLimit, window, time.Now().UTC())
		if !allowed {
			if s.config.Metrics != nil {
				s.config.Metrics.RateLimited()
			}
			w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(retryAfter)))
			writeError(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "too many requests")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				s.logger.Error("panic while handling request", "method", r.Method, "path", r.URL.Path, "panic", recovered, "request_id", requestIDFromContext(r.Context()))
				writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if token == "" {
			writeError(w, r, http.StatusUnauthorized, "TOKEN_MISSING", "Authorization Bearer token is required")
			return
		}

		authContext, err := s.auth.AuthenticateAccessToken(r.Context(), token)
		if err != nil {
			switch {
			case errors.Is(err, domain.ErrTokenExpired):
				s.recordSecurityTokenEvent(r, "security.token_expired", "TOKEN_EXPIRED")
				writeError(w, r, http.StatusUnauthorized, "TOKEN_EXPIRED", "access token or session is expired")
			case errors.Is(err, domain.ErrAccountBlocked), errors.Is(err, domain.ErrUserInactive):
				s.recordSecurityTokenEvent(r, "security.user_inactive_access", "ACCOUNT_BLOCKED")
				writeError(w, r, http.StatusForbidden, "ACCOUNT_BLOCKED", "account is blocked or deleted")
			case errors.Is(err, domain.ErrDeviceRevoked), errors.Is(err, domain.ErrInvalidToken):
				s.recordSecurityTokenEvent(r, "security.token_invalid", "TOKEN_INVALID")
				writeError(w, r, http.StatusUnauthorized, "TOKEN_INVALID", "access token is invalid")
			default:
				writeInternalError(w, r, s.logger, "authenticate access token", err)
			}
			return
		}

		ctx := context.WithValue(r.Context(), authContextKey{}, authContext)
		next(w, r.WithContext(ctx))
	}
}

func (s *Server) recordSecurityTokenEvent(r *http.Request, eventType, code string) {
	securityContext := securityContext(r, s.config.TrustProxyHeaders)
	allowed, _ := s.securityAuditLimiter.allow("security-audit:"+securityContext.IP+":"+code, 5, time.Minute, time.Now().UTC())
	if !allowed {
		return
	}
	go func() {
		_ = s.audit.Record(context.Background(), domain.AuditEventInput{
			EventType: eventType, ObjectType: "security", Result: application.AuditResultFailure,
			SourceIP: securityContext.IP, UserAgent: securityContext.UserAgent, RequestID: securityContext.RequestID,
			Metadata: map[string]any{"error_code": code},
		})
	}()
}

func currentAuth(r *http.Request) domain.AuthContext {
	authContext, _ := r.Context().Value(authContextKey{}).(domain.AuthContext)
	return authContext
}

func securityContext(r *http.Request, trustProxyHeaders bool) domain.SecurityContext {
	return domain.SecurityContext{
		IP:        clientIP(r, trustProxyHeaders),
		UserAgent: r.UserAgent(),
		RequestID: requestIDFromContext(r.Context()),
	}
}

func clientIP(r *http.Request, trustProxyHeaders bool) string {
	if trustProxyHeaders {
		if forwardedFor := r.Header.Get("X-Forwarded-For"); forwardedFor != "" {
			first := strings.TrimSpace(strings.SplitN(forwardedFor, ",", 2)[0])
			if first != "" {
				return first
			}
		}
		if realIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); realIP != "" {
			return realIP
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	if r.RemoteAddr != "" {
		return r.RemoteAddr
	}
	return "unknown"
}

type slidingWindowLimiter struct {
	mu     sync.Mutex
	events map[string][]time.Time
}

func newSlidingWindowLimiter() *slidingWindowLimiter {
	return &slidingWindowLimiter{events: make(map[string][]time.Time)}
}

func (l *slidingWindowLimiter) allow(key string, limit int, window time.Duration, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	cutoff := now.Add(-window)
	if len(l.events) > 10000 {
		for existingKey, existingEvents := range l.events {
			if len(existingEvents) == 0 || !existingEvents[len(existingEvents)-1].After(cutoff) {
				delete(l.events, existingKey)
			}
		}
	}
	events := l.events[key]
	kept := events[:0]
	for _, eventAt := range events {
		if eventAt.After(cutoff) {
			kept = append(kept, eventAt)
		}
	}
	if len(kept) == 0 {
		delete(l.events, key)
	} else {
		l.events[key] = kept
	}
	if len(kept) >= limit {
		retryAfter := kept[0].Add(window).Sub(now)
		if retryAfter < time.Second {
			retryAfter = time.Second
		}
		return false, retryAfter
	}
	l.events[key] = append(kept, now)
	return true, 0
}
