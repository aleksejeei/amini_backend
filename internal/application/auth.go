package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"amini/internal/domain"

	"github.com/google/uuid"
)

type AuthServiceConfig struct {
	RefreshTTL         time.Duration
	SessionAbsoluteTTL time.Duration
	LoginMaxAttempts   int
	LoginWindow        time.Duration
	LoginLockout       time.Duration
	PasswordDenylist   []string
}

type AuthService struct {
	users         domain.UserRepository
	devices       domain.DeviceRepository
	sessions      domain.SessionRepository
	loginAttempts domain.LoginAttemptRepository
	passwords     domain.PasswordHasher
	tokens        domain.AccessTokenProvider
	audit         *AuditService
	config        AuthServiceConfig
	publisher     domain.RealtimePublisher
	dummyHash     string
}

type ConsentInput struct {
	Accepted      bool
	PolicyVersion string
}

type RegisterInput struct {
	Username string
	Password string
	Consent  ConsentInput
	Security domain.SecurityContext
}

type LoginDeviceInput struct {
	DeviceID string
	Name     string
}

type LoginInput struct {
	Username string
	Password string
	Device   LoginDeviceInput
	Security domain.SecurityContext
}

type RefreshInput struct {
	RefreshToken string
	Security     domain.SecurityContext
}

type ChangePasswordInput struct {
	UserID          string
	Username        string
	CurrentPassword string
	NewPassword     string
	Security        domain.SecurityContext
}

type AuthResult struct {
	User             domain.User
	Device           domain.Device
	Session          domain.AuthSession
	AccessToken      domain.AuthToken
	RefreshToken     string
	RefreshExpiresAt time.Time
}

func (s *AuthService) SetRealtimePublisher(publisher domain.RealtimePublisher) {
	s.publisher = publisher
}

func NewAuthService(
	users domain.UserRepository,
	devices domain.DeviceRepository,
	sessions domain.SessionRepository,
	loginAttempts domain.LoginAttemptRepository,
	passwords domain.PasswordHasher,
	tokens domain.AccessTokenProvider,
	audit *AuditService,
	config AuthServiceConfig,
) (*AuthService, error) {
	dummyHash, err := passwords.Hash("dummy-password-for-timing-equalization")
	if err != nil {
		return nil, fmt.Errorf("create dummy password hash: %w", err)
	}
	return &AuthService{
		users:         users,
		devices:       devices,
		sessions:      sessions,
		loginAttempts: loginAttempts,
		passwords:     passwords,
		tokens:        tokens,
		audit:         audit,
		config:        config,
		dummyHash:     dummyHash,
	}, nil
}

func (s *AuthService) Register(ctx context.Context, input RegisterInput) (domain.User, error) {
	username := strings.TrimSpace(input.Username)
	usernameNormalized := normalizeUsername(username)

	violations := make([]domain.FieldViolation, 0, 4)
	if err := validateUsername(username); err != nil {
		if validationErr, ok := err.(*domain.ValidationError); ok {
			violations = append(violations, validationErr.Violations...)
		} else {
			return domain.User{}, err
		}
	}
	if err := validatePassword(input.Password, username, s.config.PasswordDenylist); err != nil {
		if validationErr, ok := err.(*domain.ValidationError); ok {
			violations = append(violations, validationErr.Violations...)
		} else {
			return domain.User{}, err
		}
	}
	if !input.Consent.Accepted {
		violations = append(violations, domain.FieldViolation{Field: "consent.accepted", Reason: "must be true"})
	}
	input.Consent.PolicyVersion = strings.TrimSpace(input.Consent.PolicyVersion)
	if input.Consent.PolicyVersion == "" {
		violations = append(violations, domain.FieldViolation{Field: "consent.policy_version", Reason: "is required"})
	} else if len(input.Consent.PolicyVersion) > 64 {
		violations = append(violations, domain.FieldViolation{Field: "consent.policy_version", Reason: "must contain at most 64 characters"})
	}
	if len(violations) > 0 {
		return domain.User{}, domain.NewValidationErrors(violations)
	}

	passwordHash, err := s.passwords.Hash(input.Password)
	if err != nil {
		return domain.User{}, fmt.Errorf("hash password: %w", err)
	}

	now := time.Now().UTC()
	user, err := s.users.CreateUser(ctx, domain.CreateUserInput{
		ID:                   uuid.NewString(),
		Username:             username,
		UsernameNormalized:   usernameNormalized,
		PasswordHash:         passwordHash,
		ConsentPolicyVersion: input.Consent.PolicyVersion,
		ConsentAt:            now,
	})
	if err != nil {
		if errors.Is(err, domain.ErrDuplicateUsername) {
			s.recordAuthAudit(ctx, input.Security, "", "", "auth.register", "user", "", AuditResultFailure, map[string]any{"reason": "duplicate_username"})
		}
		return domain.User{}, err
	}

	s.recordAuthAudit(ctx, input.Security, user.ID, "", "auth.register", "user", user.ID, AuditResultSuccess, nil)
	return user, nil
}

func (s *AuthService) Login(ctx context.Context, input LoginInput) (AuthResult, error) {
	username := strings.TrimSpace(input.Username)
	usernameNormalized := normalizeUsername(username)
	if usernameNormalized == "" || input.Password == "" {
		return AuthResult{}, domain.ErrInvalidCredentials
	}

	now := time.Now().UTC()
	if err := s.checkLoginThrottle(ctx, usernameNormalized, input.Security, now); err != nil {
		return AuthResult{}, err
	}

	authUser, err := s.users.GetAuthUserByUsername(ctx, usernameNormalized)
	if err != nil {
		if errors.Is(err, domain.ErrUserNotFound) {
			_ = s.passwords.Compare(s.dummyHash, input.Password)
			return AuthResult{}, s.failLogin(ctx, usernameNormalized, input.Security, "unknown_user")
		}
		return AuthResult{}, err
	}
	if !s.passwords.Compare(authUser.PasswordHash, input.Password) {
		return AuthResult{}, s.failLogin(ctx, usernameNormalized, input.Security, "invalid_password")
	}
	if authUser.Status != domain.UserStatusActive {
		s.recordAuthAudit(ctx, input.Security, authUser.ID, "", "auth.login", "user", authUser.ID, AuditResultFailure, map[string]any{"reason": "user_not_active"})
		return AuthResult{}, domain.ErrAccountBlocked
	}

	device, session, refreshToken, err := s.createDeviceBoundSession(ctx, authUser.ID, input.Device, input.Security, now)
	if err != nil {
		return AuthResult{}, err
	}
	if err := s.loginAttempts.ClearLoginAttempts(ctx, usernameNormalized, input.Security.IP); err != nil {
		return AuthResult{}, fmt.Errorf("clear login attempts: %w", err)
	}
	if err := s.loginAttempts.RecordLoginAttempt(ctx, usernameNormalized, input.Security.IP, true); err != nil {
		return AuthResult{}, fmt.Errorf("record successful login attempt: %w", err)
	}

	accessToken, err := s.tokens.Issue(authUser.ID, session.ID, device.ID)
	if err != nil {
		return AuthResult{}, err
	}

	s.recordAuthAudit(ctx, input.Security, authUser.ID, device.ID, "auth.login", "session", session.ID, AuditResultSuccess, nil)
	return AuthResult{
		User:             authUser.User,
		Device:           device,
		Session:          session,
		AccessToken:      accessToken,
		RefreshToken:     refreshToken,
		RefreshExpiresAt: cappedRefreshExpiresAt(now, session.AbsoluteExpiresAt, s.config.RefreshTTL),
	}, nil
}

func (s *AuthService) Refresh(ctx context.Context, input RefreshInput) (AuthResult, error) {
	presentedToken := strings.TrimSpace(input.RefreshToken)
	if presentedToken == "" {
		return AuthResult{}, domain.ErrInvalidToken
	}

	now := time.Now().UTC()
	newRefreshToken, newRefreshHash, err := generateRefreshToken()
	if err != nil {
		return AuthResult{}, err
	}

	authContext, err := s.sessions.RotateRefreshToken(ctx, domain.RotateRefreshTokenInput{
		PresentedTokenHash: hashRefreshToken(presentedToken),
		NewToken: domain.NewRefreshTokenRecord{
			ID:        uuid.NewString(),
			TokenHash: newRefreshHash,
			CreatedAt: now,
			ExpiresAt: now.Add(s.config.RefreshTTL),
		},
		SessionLastSeenAt: now,
		Now:               now,
	})
	if err != nil {
		var reuseErr *domain.RefreshTokenReuseError
		if errors.As(err, &reuseErr) {
			if s.publisher != nil {
				s.publisher.DisconnectUser(reuseErr.UserID, "refresh token reused")
			}
			s.recordAuthAudit(ctx, input.Security, reuseErr.UserID, reuseErr.DeviceID, "security.refresh_token_reused", "session", reuseErr.SessionID, AuditResultFailure, nil)
		}
		return AuthResult{}, err
	}
	if authContext.User.Status != domain.UserStatusActive {
		return AuthResult{}, domain.ErrAccountBlocked
	}
	if authContext.Device.RevokedAt != nil {
		return AuthResult{}, domain.ErrDeviceRevoked
	}
	if authContext.Session.RevokedAt != nil {
		return AuthResult{}, domain.ErrRefreshTokenExpired
	}
	if !now.Before(authContext.Session.AbsoluteExpiresAt) {
		return AuthResult{}, domain.ErrTokenExpired
	}

	accessToken, err := s.tokens.Issue(authContext.User.ID, authContext.Session.ID, authContext.Device.ID)
	if err != nil {
		return AuthResult{}, err
	}

	s.recordAuthAudit(ctx, input.Security, authContext.User.ID, authContext.Device.ID, "auth.refresh", "session", authContext.Session.ID, AuditResultSuccess, nil)
	return AuthResult{
		User:             authContext.User,
		Device:           authContext.Device,
		Session:          authContext.Session,
		AccessToken:      accessToken,
		RefreshToken:     newRefreshToken,
		RefreshExpiresAt: cappedRefreshExpiresAt(now, authContext.Session.AbsoluteExpiresAt, s.config.RefreshTTL),
	}, nil
}

func (s *AuthService) Logout(ctx context.Context, authContext domain.AuthContext, securityContext domain.SecurityContext) error {
	now := time.Now().UTC()
	if err := s.sessions.RevokeSession(ctx, authContext.Session.ID, "logout", now); err != nil {
		return err
	}
	if s.publisher != nil {
		s.publisher.DisconnectDevice(authContext.Device.ID, "logout")
	}
	s.recordAuthAudit(ctx, securityContext, authContext.User.ID, authContext.Device.ID, "auth.logout", "session", authContext.Session.ID, AuditResultSuccess, nil)
	return nil
}

func (s *AuthService) ChangePassword(ctx context.Context, input ChangePasswordInput) error {
	authUser, err := s.users.GetAuthUserByUsername(ctx, normalizeUsername(input.Username))
	if err != nil {
		return err
	}
	if !s.passwords.Compare(authUser.PasswordHash, input.CurrentPassword) {
		s.recordAuthAudit(ctx, input.Security, input.UserID, "", "auth.password_change", "user", input.UserID, AuditResultFailure, map[string]any{"reason": "invalid_current_password"})
		return domain.ErrInvalidCredentials
	}
	if err := validatePassword(input.NewPassword, authUser.Username, s.config.PasswordDenylist); err != nil {
		return err
	}

	passwordHash, err := s.passwords.Hash(input.NewPassword)
	if err != nil {
		return fmt.Errorf("hash new password: %w", err)
	}
	now := time.Now().UTC()
	if err := s.users.UpdatePasswordAndRevokeSessions(ctx, input.UserID, passwordHash, "password_change", now); err != nil {
		return err
	}
	if s.publisher != nil {
		s.publisher.DisconnectUser(input.UserID, "password changed")
	}
	s.recordAuthAudit(ctx, input.Security, input.UserID, "", "auth.password_change", "user", input.UserID, AuditResultSuccess, nil)
	return nil
}

func (s *AuthService) AuthenticateAccessToken(ctx context.Context, token string) (domain.AuthContext, error) {
	claims, err := s.tokens.Parse(token)
	if err != nil {
		return domain.AuthContext{}, err
	}
	authContext, err := s.sessions.GetAuthContext(ctx, claims.SessionID)
	if err != nil {
		if errors.Is(err, domain.ErrSessionNotFound) {
			return domain.AuthContext{}, domain.ErrInvalidToken
		}
		return domain.AuthContext{}, err
	}

	now := time.Now().UTC()
	if authContext.User.ID != claims.UserID || authContext.Device.ID != claims.DeviceID || authContext.Session.ID != claims.SessionID {
		return domain.AuthContext{}, domain.ErrInvalidToken
	}
	if authContext.Device.RevokedAt != nil {
		return domain.AuthContext{}, domain.ErrDeviceRevoked
	}
	if authContext.Session.RevokedAt != nil {
		return domain.AuthContext{}, domain.ErrInvalidToken
	}
	if !now.Before(authContext.Session.AbsoluteExpiresAt) {
		return domain.AuthContext{}, domain.ErrTokenExpired
	}
	if authContext.User.Status != domain.UserStatusActive {
		return domain.AuthContext{}, domain.ErrAccountBlocked
	}

	if now.Sub(authContext.Session.LastSeenAt) >= time.Minute {
		if err := s.sessions.TouchSession(ctx, authContext.Session.ID, now); err != nil {
			return domain.AuthContext{}, fmt.Errorf("touch session: %w", err)
		}
		authContext.Session.LastSeenAt = now
	}
	authContext.AccessTokenExpiresAt = claims.ExpiresAt
	return authContext, nil
}

func (s *AuthService) checkLoginThrottle(ctx context.Context, usernameNormalized string, securityContext domain.SecurityContext, now time.Time) error {
	count, latestFailure, err := s.loginAttempts.FailedLoginWindow(ctx, usernameNormalized, securityContext.IP, now.Add(-s.config.LoginWindow))
	if err != nil {
		return fmt.Errorf("check login throttle: %w", err)
	}
	if count < s.config.LoginMaxAttempts {
		return nil
	}
	lockoutEndsAt := latestFailure.Add(s.config.LoginLockout)
	if !now.Before(lockoutEndsAt) {
		return nil
	}
	retryAfter := lockoutEndsAt.Sub(now)
	s.recordAuthAudit(ctx, securityContext, "", "", "security.login_rate_limited", "username", usernameNormalized, AuditResultFailure, map[string]any{"attempts": count})
	return &domain.RateLimitedError{RetryAfter: retryAfter}
}

func (s *AuthService) failLogin(ctx context.Context, usernameNormalized string, securityContext domain.SecurityContext, reason string) error {
	if err := s.loginAttempts.RecordLoginAttempt(ctx, usernameNormalized, securityContext.IP, false); err != nil {
		return fmt.Errorf("record failed login attempt: %w", err)
	}
	s.recordAuthAudit(ctx, securityContext, "", "", "auth.login", "username", usernameNormalized, AuditResultFailure, map[string]any{"reason": reason})
	return domain.ErrInvalidCredentials
}

func (s *AuthService) createDeviceBoundSession(ctx context.Context, userID string, input LoginDeviceInput, securityContext domain.SecurityContext, now time.Time) (domain.Device, domain.AuthSession, string, error) {
	absoluteExpiresAt := now.Add(s.config.SessionAbsoluteTTL)
	refreshExpiresAt := cappedRefreshExpiresAt(now, absoluteExpiresAt, s.config.RefreshTTL)

	refreshToken, refreshHash, err := generateRefreshToken()
	if err != nil {
		return domain.Device{}, domain.AuthSession{}, "", err
	}
	sessionID := uuid.NewString()
	refresh := domain.NewRefreshTokenRecord{
		ID:        uuid.NewString(),
		SessionID: sessionID,
		TokenHash: refreshHash,
		CreatedAt: now,
		ExpiresAt: refreshExpiresAt,
	}

	deviceID := strings.TrimSpace(input.DeviceID)
	name := strings.TrimSpace(input.Name)
	if deviceID != "" {
		if err := validateUUID(deviceID, "device.device_id"); err != nil {
			return domain.Device{}, domain.AuthSession{}, "", err
		}
		if name != "" {
			return domain.Device{}, domain.AuthSession{}, "", domain.NewValidationError("device.name", "must be empty when signing in with an existing device")
		}
		session := domain.NewSessionRecord{
			ID:                sessionID,
			UserID:            userID,
			DeviceID:          deviceID,
			CreatedAt:         now,
			LastSeenAt:        now,
			AbsoluteExpiresAt: absoluteExpiresAt,
			IP:                truncateString(securityContext.IP, 128),
			UserAgent:         truncateString(securityContext.UserAgent, 512),
		}
		device, authSession, err := s.devices.CreateSessionWithExistingDevice(ctx, deviceID, session, refresh)
		if err != nil {
			return domain.Device{}, domain.AuthSession{}, "", err
		}
		return device, authSession, refreshToken, nil
	}

	if err := validateDeviceName(name); err != nil {
		return domain.Device{}, domain.AuthSession{}, "", err
	}
	newDeviceID := uuid.NewString()
	deviceRecord := domain.NewDeviceRecord{
		ID:         newDeviceID,
		UserID:     userID,
		Name:       name,
		CreatedAt:  now,
		LastSeenAt: now,
	}
	session := domain.NewSessionRecord{
		ID:                sessionID,
		UserID:            userID,
		DeviceID:          newDeviceID,
		CreatedAt:         now,
		LastSeenAt:        now,
		AbsoluteExpiresAt: absoluteExpiresAt,
		IP:                truncateString(securityContext.IP, 128),
		UserAgent:         truncateString(securityContext.UserAgent, 512),
	}
	device, authSession, err := s.devices.CreateSessionWithNewDevice(ctx, deviceRecord, session, refresh)
	if err != nil {
		return domain.Device{}, domain.AuthSession{}, "", err
	}
	s.recordAuthAudit(ctx, securityContext, userID, device.ID, "device.created", "device", device.ID, AuditResultSuccess, nil)
	return device, authSession, refreshToken, nil
}

func (s *AuthService) recordAuthAudit(ctx context.Context, securityContext domain.SecurityContext, userID, deviceID, eventType, objectType, objectID, result string, metadata map[string]any) {
	actorUserID, actorDeviceID := auditActor(userID, deviceID)
	_ = s.audit.Record(ctx, domain.AuditEventInput{
		ActorUserID:   actorUserID,
		ActorDeviceID: actorDeviceID,
		EventType:     eventType,
		ObjectType:    objectType,
		ObjectID:      objectID,
		Result:        result,
		SourceIP:      securityContext.IP,
		UserAgent:     securityContext.UserAgent,
		RequestID:     securityContext.RequestID,
		Metadata:      metadata,
	})
}

func cappedRefreshExpiresAt(now, absoluteExpiresAt time.Time, refreshTTL time.Duration) time.Time {
	expiresAt := now.Add(refreshTTL)
	if expiresAt.After(absoluteExpiresAt) {
		return absoluteExpiresAt
	}
	return expiresAt
}

func generateRefreshToken() (token, tokenHash string, err error) {
	randomBytes := make([]byte, 32)
	if _, err := rand.Read(randomBytes); err != nil {
		return "", "", fmt.Errorf("generate refresh token: %w", err)
	}
	token = base64.RawURLEncoding.EncodeToString(randomBytes)
	return token, hashRefreshToken(token), nil
}

func hashRefreshToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func truncateString(value string, maxLength int) string {
	if len(value) <= maxLength {
		return value
	}
	return value[:maxLength]
}
