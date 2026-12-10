package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"amini/internal/application"
	"amini/internal/domain"
)

const refreshCookieName = "amini_refresh"

type consentRequest struct {
	Accepted      bool   `json:"accepted"`
	PolicyVersion string `json:"policy_version"`
}

type registerRequest struct {
	Username string         `json:"username"`
	Password string         `json:"password"`
	Consent  consentRequest `json:"consent"`
}

type loginDeviceRequest struct {
	DeviceID string `json:"device_id"`
	Name     string `json:"name"`
}

type loginRequest struct {
	Username string              `json:"username"`
	Password string              `json:"password"`
	Device   *loginDeviceRequest `json:"device"`
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	securityContext := securityContext(r, s.config.TrustProxyHeaders)
	allowed, retryAfter := s.registrationLimiter.allow("register:"+securityContext.IP, s.config.RegistrationRateLimit, s.config.RegistrationWindow, time.Now().UTC())
	if !allowed {
		if s.config.Metrics != nil {
			s.config.Metrics.RateLimited()
		}
		_ = s.audit.Record(r.Context(), domain.AuditEventInput{
			EventType:  "security.registration_rate_limited",
			ObjectType: "ip",
			ObjectID:   securityContext.IP,
			Result:     application.AuditResultFailure,
			SourceIP:   securityContext.IP,
			UserAgent:  securityContext.UserAgent,
			RequestID:  securityContext.RequestID,
		})
		w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(retryAfter)))
		writeError(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "too many registration attempts")
		return
	}

	var request registerRequest
	if err := decodeJSON(w, r, &request, s.config.MaxJSONBodyBytes); err != nil {
		writeDecodeError(w, r, err)
		return
	}

	user, err := s.auth.Register(r.Context(), application.RegisterInput{
		Username: request.Username,
		Password: request.Password,
		Consent: application.ConsentInput{
			Accepted:      request.Consent.Accepted,
			PolicyVersion: request.Consent.PolicyVersion,
		},
		Security: securityContext,
	})
	if err != nil {
		switch {
		case writeValidationError(w, r, err):
		case errors.Is(err, domain.ErrDuplicateUsername):
			writeError(w, r, http.StatusConflict, "USERNAME_TAKEN", "username is already registered")
		default:
			writeInternalError(w, r, s.logger, "register user", err)
		}
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"id":         user.ID,
		"username":   user.Username,
		"created_at": unixMillisHTTP(user.CreatedAt),
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var request loginRequest
	if err := decodeJSON(w, r, &request, s.config.MaxJSONBodyBytes); err != nil {
		writeDecodeError(w, r, err)
		return
	}
	if request.Device == nil {
		writeValidationFailure(w, r, domain.NewValidationError("device", "is required"))
		return
	}

	result, err := s.auth.Login(r.Context(), application.LoginInput{
		Username: request.Username,
		Password: request.Password,
		Device: application.LoginDeviceInput{
			DeviceID: request.Device.DeviceID,
			Name:     request.Device.Name,
		},
		Security: securityContext(r, s.config.TrustProxyHeaders),
	})
	if err != nil {
		s.writeAuthFlowError(w, r, err, "login user")
		return
	}

	s.setRefreshCookie(w, result.RefreshToken, result.RefreshExpiresAt)
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": result.AccessToken.Token,
		"token_type":   result.AccessToken.TokenType,
		"expires_in":   expiresInSeconds(result.AccessToken.ExpiresAt),
		"device_id":    result.Device.ID,
		"user": map[string]any{
			"id":         result.User.ID,
			"username":   result.User.Username,
			"created_at": unixMillisHTTP(result.User.CreatedAt),
		},
	})
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(refreshCookieName)
	if err != nil || cookie.Value == "" {
		writeError(w, r, http.StatusUnauthorized, "TOKEN_MISSING", "refresh token cookie is required")
		return
	}

	result, err := s.auth.Refresh(r.Context(), application.RefreshInput{
		RefreshToken: cookie.Value,
		Security:     securityContext(r, s.config.TrustProxyHeaders),
	})
	if err != nil {
		s.clearRefreshCookie(w)
		s.writeAuthFlowError(w, r, err, "refresh session")
		return
	}

	s.setRefreshCookie(w, result.RefreshToken, result.RefreshExpiresAt)
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": result.AccessToken.Token,
		"token_type":   result.AccessToken.TokenType,
		"expires_in":   expiresInSeconds(result.AccessToken.ExpiresAt),
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	authContext := currentAuth(r)
	if err := s.auth.Logout(r.Context(), authContext, securityContext(r, s.config.TrustProxyHeaders)); err != nil {
		writeInternalError(w, r, s.logger, "logout", err)
		return
	}
	s.clearRefreshCookie(w)
	writeNoContent(w)
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var request changePasswordRequest
	if err := decodeJSON(w, r, &request, s.config.MaxJSONBodyBytes); err != nil {
		writeDecodeError(w, r, err)
		return
	}
	authContext := currentAuth(r)
	err := s.auth.ChangePassword(r.Context(), application.ChangePasswordInput{
		UserID:          authContext.User.ID,
		Username:        authContext.User.Username,
		CurrentPassword: request.CurrentPassword,
		NewPassword:     request.NewPassword,
		Security:        securityContext(r, s.config.TrustProxyHeaders),
	})
	if err != nil {
		switch {
		case writeValidationError(w, r, err):
		case errors.Is(err, domain.ErrInvalidCredentials):
			writeError(w, r, http.StatusUnauthorized, "INVALID_CREDENTIALS", "current password is incorrect")
		default:
			writeInternalError(w, r, s.logger, "change password", err)
		}
		return
	}
	s.clearRefreshCookie(w)
	writeNoContent(w)
}

func (s *Server) writeAuthFlowError(w http.ResponseWriter, r *http.Request, err error, operation string) {
	var rateLimited *domain.RateLimitedError
	switch {
	case writeValidationError(w, r, err):
	case errors.As(err, &rateLimited):
		if s.config.Metrics != nil {
			s.config.Metrics.RateLimited()
		}
		seconds := retryAfterSeconds(rateLimited.RetryAfter)
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		writeError(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "too many authentication attempts")
	case errors.Is(err, domain.ErrInvalidCredentials):
		if s.config.Metrics != nil {
			s.config.Metrics.AuthFailure()
		}
		writeError(w, r, http.StatusUnauthorized, "INVALID_CREDENTIALS", "username or password is incorrect")
	case errors.Is(err, domain.ErrAccountBlocked), errors.Is(err, domain.ErrUserInactive):
		writeError(w, r, http.StatusForbidden, "ACCOUNT_BLOCKED", "account is blocked or deleted")
	case errors.Is(err, domain.ErrRefreshTokenReused):
		writeError(w, r, http.StatusUnauthorized, "TOKEN_REUSED", "refresh token was already used")
	case errors.Is(err, domain.ErrRefreshTokenExpired):
		writeError(w, r, http.StatusUnauthorized, "REFRESH_EXPIRED", "refresh token is expired or revoked")
	case errors.Is(err, domain.ErrTokenExpired):
		writeError(w, r, http.StatusUnauthorized, "TOKEN_EXPIRED", "token or session is expired")
	case errors.Is(err, domain.ErrDeviceRevoked), errors.Is(err, domain.ErrInvalidToken):
		writeError(w, r, http.StatusUnauthorized, "TOKEN_INVALID", "token is invalid")
	case errors.Is(err, domain.ErrDeviceNotFound):
		writeError(w, r, http.StatusUnauthorized, "INVALID_CREDENTIALS", "username, password or device is invalid")
	case errors.Is(err, domain.ErrDeviceLimitExceeded):
		writeError(w, r, http.StatusConflict, "DEVICE_LIMIT_EXCEEDED", "active device limit exceeded")
	default:
		writeInternalError(w, r, s.logger, operation, err)
	}
}

func retryAfterSeconds(duration time.Duration) int {
	if duration <= 0 {
		return 1
	}
	return int((duration + time.Second - time.Nanosecond) / time.Second)
}

func expiresInSeconds(expiresAt time.Time) int64 {
	expiresIn := int64(time.Until(expiresAt).Seconds())
	if expiresIn < 0 {
		return 0
	}
	return expiresIn
}

func unixMillisHTTP(value time.Time) int64 {
	return value.UnixNano() / int64(time.Millisecond)
}

func (s *Server) setRefreshCookie(w http.ResponseWriter, token string, expiresAt time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    token,
		Path:     "/auth/refresh",
		Expires:  expiresAt,
		HttpOnly: true,
		Secure:   s.config.CookieSecure,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) clearRefreshCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    "",
		Path:     "/auth/refresh",
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.config.CookieSecure,
		SameSite: http.SameSiteStrictMode,
	})
}
