package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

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
			writeError(w, r, http.StatusUnauthorized, "TOKEN_INVALID", "Authorization Bearer token is required")
			return
		}

		authContext, err := s.auth.AuthenticateAccessToken(r.Context(), token)
		if err != nil {
			switch {
			case errors.Is(err, domain.ErrTokenExpired):
				writeError(w, r, http.StatusUnauthorized, "TOKEN_EXPIRED", "access token or session is expired")
			case errors.Is(err, domain.ErrUserInactive):
				writeError(w, r, http.StatusForbidden, "ACCESS_DENIED", "user is not active")
			case errors.Is(err, domain.ErrInvalidToken):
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
	events := l.events[key]
	kept := events[:0]
	for _, eventAt := range events {
		if eventAt.After(cutoff) {
			kept = append(kept, eventAt)
		}
	}
	if len(kept) >= limit {
		retryAfter := kept[0].Add(window).Sub(now)
		if retryAfter < time.Second {
			retryAfter = time.Second
		}
		l.events[key] = kept
		return false, retryAfter
	}
	kept = append(kept, now)
	l.events[key] = kept
	return true, 0
}
