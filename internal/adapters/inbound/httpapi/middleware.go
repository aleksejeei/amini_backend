package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"amini/internal/domain"
)

type userContextKey struct{}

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

func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if token == "" {
			writeError(w, http.StatusUnauthorized, "missing_token", "Authorization Bearer token is required")
			return
		}

		user, err := s.auth.AuthenticateToken(r.Context(), token)
		if err != nil {
			switch {
			case errors.Is(err, domain.ErrTokenUserNotFound):
				writeError(w, http.StatusUnauthorized, "invalid_token", "token user no longer exists")
			case errors.Is(err, domain.ErrInvalidToken):
				writeError(w, http.StatusUnauthorized, "invalid_token", "token is invalid or expired")
			default:
				writeInternalError(w, s.logger, "load token user", err)
			}
			return
		}

		ctx := context.WithValue(r.Context(), userContextKey{}, user)
		next(w, r.WithContext(ctx))
	}
}

func currentUser(r *http.Request) domain.User {
	user, _ := r.Context().Value(userContextKey{}).(domain.User)
	return user
}
