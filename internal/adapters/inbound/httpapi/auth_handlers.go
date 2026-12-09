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
	DeviceID     string `json:"device_id"`
	Name         string `json:"name"`
	PublicKey    string `json:"public_key"`
	KeyAlgorithm string `json:"key_algorithm"`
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

type authResponse struct {
	AccessToken string         `json:"access_token"`
	TokenType   string         `json:"token_type"`
	ExpiresAt   time.Time      `json:"expires_at"`
	ExpiresIn   int64          `json:"expires_in"`
	User        userResponse   `json:"user"`
	Device      deviceResponse `json:"device"`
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
			writeError(w, r, http.StatusConflict, "CONFLICT", "username is already registered")
		default:
			writeInternalError(w, r, s.logger, "register user", err)
		}
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{"user": toUserResponse(user)})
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
			DeviceID:     request.Device.DeviceID,
			Name:         request.Device.Name,
			PublicKey:    request.Device.PublicKey,
			KeyAlgorithm: request.Device.KeyAlgorithm,
		},
		Security: securityContext(r, s.config.TrustProxyHeaders),
	})
	if err != nil {
		if s.writeAuthFlowError(w, r, err, "login user") {
			return
		}
		return
	}

	s.setRefreshCookie(w, result.RefreshToken, result.Session.IdleExpiresAt)
	writeJSON(w, http.StatusOK, toAuthResponse(result))
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(refreshCookieName)
	if err != nil || cookie.Value == "" {
		writeError(w, r, http.StatusUnauthorized, "TOKEN_INVALID", "refresh token cookie is required")
		return
	}

	result, err := s.auth.Refresh(r.Context(), application.RefreshInput{
		RefreshToken: cookie.Value,
		Security:     securityContext(r, s.config.TrustProxyHeaders),
	})
	if err != nil {
		s.clearRefreshCookie(w)
		if s.writeAuthFlowError(w, r, err, "refresh session") {
			return
		}
		return
	}

	s.setRefreshCookie(w, result.RefreshToken, result.Session.IdleExpiresAt)
	writeJSON(w, http.StatusOK, toAuthResponse(result))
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
			writeError(w, r, http.StatusUnauthorized, "AUTH_INVALID_CREDENTIALS", "current password is incorrect")
		default:
			writeInternalError(w, r, s.logger, "change password", err)
		}
		return
	}
	s.clearRefreshCookie(w)
	writeNoContent(w)
}

func (s *Server) writeAuthFlowError(w http.ResponseWriter, r *http.Request, err error, operation string) bool {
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
		writeError(w, r, http.StatusUnauthorized, "AUTH_INVALID_CREDENTIALS", "username or password is incorrect")
	case errors.Is(err, domain.ErrUserInactive):
		writeError(w, r, http.StatusForbidden, "ACCESS_DENIED", "user is not active")
	case errors.Is(err, domain.ErrRefreshTokenReused):
		writeError(w, r, http.StatusUnauthorized, "TOKEN_REUSED", "refresh token was already used")
	case errors.Is(err, domain.ErrTokenExpired):
		writeError(w, r, http.StatusUnauthorized, "TOKEN_EXPIRED", "token or session is expired")
	case errors.Is(err, domain.ErrInvalidToken):
		writeError(w, r, http.StatusUnauthorized, "TOKEN_INVALID", "token is invalid")
	case errors.Is(err, domain.ErrDeviceNotFound):
		writeError(w, r, http.StatusUnauthorized, "AUTH_INVALID_CREDENTIALS", "username, password or device is invalid")
	case errors.Is(err, domain.ErrDeviceLimitExceeded):
		writeError(w, r, http.StatusConflict, "CONFLICT", "active device limit exceeded")
	default:
		writeInternalError(w, r, s.logger, operation, err)
	}
	return true
}

func retryAfterSeconds(duration time.Duration) int {
	if duration <= 0 {
		return 1
	}
	return int((duration + time.Second - time.Nanosecond) / time.Second)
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

func toAuthResponse(result application.AuthResult) authResponse {
	expiresIn := int64(time.Until(result.AccessToken.ExpiresAt).Seconds())
	if expiresIn < 0 {
		expiresIn = 0
	}
	return authResponse{
		AccessToken: result.AccessToken.Token,
		TokenType:   result.AccessToken.TokenType,
		ExpiresAt:   result.AccessToken.ExpiresAt,
		ExpiresIn:   expiresIn,
		User:        toUserResponse(result.User),
		Device:      toDeviceResponse(result.Device),
	}
}
