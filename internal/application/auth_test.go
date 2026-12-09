package application

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"amini/internal/adapters/outbound/security"
	"amini/internal/domain"
)

type authFakeStore struct {
	mu                 sync.Mutex
	users              map[string]domain.AuthUser
	devices            map[string]domain.Device
	sessions           map[string]domain.AuthSession
	refreshTokens      map[string]domain.RefreshToken
	loginFailureCounts map[string]int
	auditEvents        []domain.AuditEventInput
}

func newAuthFakeStore() *authFakeStore {
	return &authFakeStore{
		users:              make(map[string]domain.AuthUser),
		devices:            make(map[string]domain.Device),
		sessions:           make(map[string]domain.AuthSession),
		refreshTokens:      make(map[string]domain.RefreshToken),
		loginFailureCounts: make(map[string]int),
	}
}

func loginAttemptKey(usernameNormalized, ip string) string {
	return usernameNormalized + "|" + ip
}

func (s *authFakeStore) CreateUser(_ context.Context, input domain.CreateUserInput) (domain.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, user := range s.users {
		if user.UsernameNormalized == input.UsernameNormalized {
			return domain.User{}, domain.ErrDuplicateUsername
		}
	}
	user := domain.User{
		ID:                   input.ID,
		Username:             input.Username,
		UsernameNormalized:   input.UsernameNormalized,
		Status:               domain.UserStatusActive,
		Role:                 domain.UserRoleUser,
		ConsentPolicyVersion: input.ConsentPolicyVersion,
		ConsentAt:            input.ConsentAt,
		CreatedAt:            input.ConsentAt,
		UpdatedAt:            input.ConsentAt,
	}
	s.users[user.ID] = domain.AuthUser{User: user, PasswordHash: input.PasswordHash}
	return user, nil
}

func (s *authFakeStore) GetAuthUserByUsername(_ context.Context, usernameNormalized string) (domain.AuthUser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, user := range s.users {
		if user.UsernameNormalized == usernameNormalized {
			return user, nil
		}
	}
	return domain.AuthUser{}, domain.ErrUserNotFound
}

func (s *authFakeStore) GetUserByID(_ context.Context, userID string) (domain.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, ok := s.users[userID]
	if !ok {
		return domain.User{}, domain.ErrUserNotFound
	}
	return user.User, nil
}

func (s *authFakeStore) SearchUsers(_ context.Context, _, _ string, _ int) ([]domain.User, error) {
	return nil, errors.New("not implemented in fake")
}

func (s *authFakeStore) UpdatePasswordAndRevokeSessions(_ context.Context, userID, passwordHash, reason string, revokedAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, ok := s.users[userID]
	if !ok {
		return domain.ErrUserNotFound
	}
	user.PasswordHash = passwordHash
	s.users[userID] = user
	for sessionID, session := range s.sessions {
		if session.UserID == userID && session.RevokedAt == nil {
			session.RevokedAt = &revokedAt
			session.RevokeReason = &reason
			s.sessions[sessionID] = session
		}
	}
	for hash, token := range s.refreshTokens {
		if session, ok := s.sessions[token.SessionID]; ok && session.UserID == userID && token.RevokedAt == nil {
			token.RevokedAt = &revokedAt
			s.refreshTokens[hash] = token
		}
	}
	return nil
}

func (s *authFakeStore) CreateSessionWithNewDevice(_ context.Context, deviceRecord domain.NewDeviceRecord, session domain.NewSessionRecord, refreshToken domain.NewRefreshTokenRecord) (domain.Device, domain.AuthSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	activeDevices := 0
	for _, device := range s.devices {
		if device.UserID == deviceRecord.UserID && device.RevokedAt == nil {
			activeDevices++
		}
	}
	if activeDevices >= 5 {
		return domain.Device{}, domain.AuthSession{}, domain.ErrDeviceLimitExceeded
	}
	device := domain.Device{
		ID:             deviceRecord.ID,
		UserID:         deviceRecord.UserID,
		Name:           deviceRecord.Name,
		PublicKey:      deviceRecord.PublicKey,
		KeyAlgorithm:   deviceRecord.KeyAlgorithm,
		KeyFingerprint: deviceRecord.KeyFingerprint,
		CreatedAt:      deviceRecord.CreatedAt,
		UpdatedAt:      deviceRecord.CreatedAt,
		LastSeenAt:     &deviceRecord.LastSeenAt,
	}
	authSession := authSessionFromRecord(session)
	s.devices[device.ID] = device
	s.sessions[authSession.ID] = authSession
	s.refreshTokens[refreshToken.TokenHash] = refreshTokenFromRecord(refreshToken)
	return device, authSession, nil
}

func (s *authFakeStore) CreateSessionWithExistingDevice(_ context.Context, deviceID string, session domain.NewSessionRecord, refreshToken domain.NewRefreshTokenRecord) (domain.Device, domain.AuthSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	device, ok := s.devices[deviceID]
	if !ok || device.UserID != session.UserID || device.RevokedAt != nil {
		return domain.Device{}, domain.AuthSession{}, domain.ErrDeviceNotFound
	}
	authSession := authSessionFromRecord(session)
	device.LastSeenAt = &session.LastSeenAt
	s.devices[device.ID] = device
	s.sessions[authSession.ID] = authSession
	s.refreshTokens[refreshToken.TokenHash] = refreshTokenFromRecord(refreshToken)
	return device, authSession, nil
}

func (s *authFakeStore) ListDevicesByUser(_ context.Context, userID string) ([]domain.Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]domain.Device, 0)
	for _, device := range s.devices {
		if device.UserID == userID {
			result = append(result, device)
		}
	}
	return result, nil
}

func (s *authFakeStore) ListActiveDevicesByUser(_ context.Context, userID string) ([]domain.Device, error) {
	devices, err := s.ListDevicesByUser(context.Background(), userID)
	if err != nil {
		return nil, err
	}
	result := devices[:0]
	for _, device := range devices {
		if device.RevokedAt == nil {
			result = append(result, device)
		}
	}
	return result, nil
}

func (s *authFakeStore) RotateDeviceKey(_ context.Context, userID, deviceID, name, publicKey, algorithm, fingerprint string) (domain.Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	device, ok := s.devices[deviceID]
	if !ok || device.UserID != userID || device.RevokedAt != nil {
		return domain.Device{}, domain.ErrDeviceNotFound
	}
	device.PublicKey = publicKey
	device.KeyAlgorithm = algorithm
	device.KeyFingerprint = fingerprint
	if name != "" {
		device.Name = name
	}
	s.devices[deviceID] = device
	return device, nil
}

func (s *authFakeStore) RevokeDeviceAndSessions(_ context.Context, userID, deviceID, reason string, revokedAt time.Time) (domain.Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	device, ok := s.devices[deviceID]
	if !ok || device.UserID != userID {
		return domain.Device{}, domain.ErrDeviceNotFound
	}
	device.RevokedAt = &revokedAt
	s.devices[deviceID] = device
	for sessionID, session := range s.sessions {
		if session.DeviceID == deviceID && session.RevokedAt == nil {
			session.RevokedAt = &revokedAt
			session.RevokeReason = &reason
			s.sessions[sessionID] = session
		}
	}
	for hash, token := range s.refreshTokens {
		if session, ok := s.sessions[token.SessionID]; ok && session.DeviceID == deviceID && token.RevokedAt == nil {
			token.RevokedAt = &revokedAt
			s.refreshTokens[hash] = token
		}
	}
	return device, nil
}

func (s *authFakeStore) GetAuthContext(_ context.Context, sessionID string) (domain.AuthContext, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authContextLocked(sessionID)
}

func (s *authFakeStore) authContextLocked(sessionID string) (domain.AuthContext, error) {
	session, ok := s.sessions[sessionID]
	if !ok {
		return domain.AuthContext{}, domain.ErrSessionNotFound
	}
	user, ok := s.users[session.UserID]
	if !ok {
		return domain.AuthContext{}, domain.ErrUserNotFound
	}
	device, ok := s.devices[session.DeviceID]
	if !ok {
		return domain.AuthContext{}, domain.ErrDeviceNotFound
	}
	return domain.AuthContext{User: user.User, Device: device, Session: session}, nil
}

func (s *authFakeStore) TouchSession(_ context.Context, sessionID string, seenAt, idleExpiresAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[sessionID]
	if !ok || session.RevokedAt != nil {
		return nil
	}
	session.LastSeenAt = seenAt
	session.IdleExpiresAt = idleExpiresAt
	s.sessions[sessionID] = session
	return nil
}

func (s *authFakeStore) RotateRefreshToken(_ context.Context, input domain.RotateRefreshTokenInput) (domain.AuthContext, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	token, ok := s.refreshTokens[input.PresentedTokenHash]
	if !ok {
		return domain.AuthContext{}, domain.ErrInvalidToken
	}
	session := s.sessions[token.SessionID]
	if token.UsedAt != nil {
		session.RevokedAt = &input.Now
		reason := "refresh_token_reused"
		session.RevokeReason = &reason
		s.sessions[session.ID] = session
		for hash, item := range s.refreshTokens {
			if item.SessionID == session.ID && item.RevokedAt == nil {
				item.RevokedAt = &input.Now
				s.refreshTokens[hash] = item
			}
		}
		return domain.AuthContext{}, &domain.RefreshTokenReuseError{UserID: session.UserID, DeviceID: session.DeviceID, SessionID: session.ID}
	}
	if token.RevokedAt != nil || session.RevokedAt != nil {
		return domain.AuthContext{}, domain.ErrInvalidToken
	}
	if !input.Now.Before(token.ExpiresAt) || !input.Now.Before(session.IdleExpiresAt) || !input.Now.Before(session.AbsoluteExpiresAt) {
		return domain.AuthContext{}, domain.ErrTokenExpired
	}
	token.UsedAt = &input.Now
	token.ReplacedByTokenID = &input.NewToken.ID
	s.refreshTokens[input.PresentedTokenHash] = token

	newToken := input.NewToken
	newToken.SessionID = session.ID
	if newToken.ExpiresAt.After(session.AbsoluteExpiresAt) {
		newToken.ExpiresAt = session.AbsoluteExpiresAt
	}
	s.refreshTokens[newToken.TokenHash] = refreshTokenFromRecord(newToken)

	idleExpiresAt := input.SessionIdleExpiresAt
	if idleExpiresAt.After(session.AbsoluteExpiresAt) {
		idleExpiresAt = session.AbsoluteExpiresAt
	}
	session.LastSeenAt = input.SessionLastSeenAt
	session.IdleExpiresAt = idleExpiresAt
	s.sessions[session.ID] = session
	return s.authContextLocked(session.ID)
}

func (s *authFakeStore) RevokeSession(_ context.Context, sessionID, reason string, revokedAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[sessionID]
	if !ok {
		return domain.ErrSessionNotFound
	}
	session.RevokedAt = &revokedAt
	session.RevokeReason = &reason
	s.sessions[sessionID] = session
	for hash, token := range s.refreshTokens {
		if token.SessionID == sessionID && token.RevokedAt == nil {
			token.RevokedAt = &revokedAt
			s.refreshTokens[hash] = token
		}
	}
	return nil
}

func (s *authFakeStore) RevokeAllUserSessions(_ context.Context, userID, reason string, revokedAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for sessionID, session := range s.sessions {
		if session.UserID == userID && session.RevokedAt == nil {
			session.RevokedAt = &revokedAt
			session.RevokeReason = &reason
			s.sessions[sessionID] = session
		}
	}
	for hash, token := range s.refreshTokens {
		if session, ok := s.sessions[token.SessionID]; ok && session.UserID == userID && token.RevokedAt == nil {
			token.RevokedAt = &revokedAt
			s.refreshTokens[hash] = token
		}
	}
	return nil
}

func (s *authFakeStore) FailedLoginWindow(_ context.Context, usernameNormalized, ip string, _ time.Time) (int, time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := s.loginFailureCounts[loginAttemptKey(usernameNormalized, ip)]
	if count == 0 {
		return 0, time.Time{}, nil
	}
	return count, time.Now().UTC(), nil
}

func (s *authFakeStore) RecordLoginAttempt(_ context.Context, usernameNormalized, ip string, success bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := loginAttemptKey(usernameNormalized, ip)
	if success {
		return nil
	}
	s.loginFailureCounts[key]++
	return nil
}

func (s *authFakeStore) ClearLoginAttempts(_ context.Context, usernameNormalized, ip string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.loginFailureCounts, loginAttemptKey(usernameNormalized, ip))
	return nil
}

func (s *authFakeStore) AppendAuditEvent(_ context.Context, input domain.AuditEventInput) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.auditEvents = append(s.auditEvents, input)
	return nil
}

func authSessionFromRecord(record domain.NewSessionRecord) domain.AuthSession {
	return domain.AuthSession{
		ID:                record.ID,
		UserID:            record.UserID,
		DeviceID:          record.DeviceID,
		CreatedAt:         record.CreatedAt,
		LastSeenAt:        record.LastSeenAt,
		IdleExpiresAt:     record.IdleExpiresAt,
		AbsoluteExpiresAt: record.AbsoluteExpiresAt,
		IP:                record.IP,
		UserAgent:         record.UserAgent,
	}
}

func refreshTokenFromRecord(record domain.NewRefreshTokenRecord) domain.RefreshToken {
	return domain.RefreshToken{
		ID:        record.ID,
		SessionID: record.SessionID,
		TokenHash: record.TokenHash,
		CreatedAt: record.CreatedAt,
		ExpiresAt: record.ExpiresAt,
	}
}

func newTestAuthService(t *testing.T) (*AuthService, *authFakeStore) {
	t.Helper()
	store := newAuthFakeStore()
	audit := NewAuditService(store)
	hasher := security.NewArgon2idPasswordHasher(8*1024, 1, 1)
	tokens := security.NewJWTAccessTokenService("test-secret-test-secret-test-secret", 15*time.Minute)
	service, err := NewAuthService(store, store, store, store, hasher, tokens, audit, AuthServiceConfig{
		SessionIdleTTL:     8 * time.Hour,
		SessionAbsoluteTTL: 12 * time.Hour,
		LoginMaxAttempts:   5,
		LoginWindow:        15 * time.Minute,
		LoginLockout:       15 * time.Minute,
	})
	if err != nil {
		t.Fatalf("create auth service: %v", err)
	}
	return service, store
}

func testSecurityContext() domain.SecurityContext {
	return domain.SecurityContext{IP: "127.0.0.1", UserAgent: "unit-test", RequestID: "test-request-id"}
}

func registerTestUser(t *testing.T, service *AuthService, username, password string) domain.User {
	t.Helper()
	user, err := service.Register(context.Background(), RegisterInput{
		Username: username,
		Password: password,
		Consent:  ConsentInput{Accepted: true, PolicyVersion: "1.0"},
		Security: testSecurityContext(),
	})
	if err != nil {
		t.Fatalf("register user: %v", err)
	}
	return user
}

func testDevicePublicKey(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate device key: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatalf("marshal device key: %v", err)
	}
	return base64.StdEncoding.EncodeToString(der)
}

func loginTestUser(t *testing.T, service *AuthService, username, password, publicKey string) AuthResult {
	t.Helper()
	result, err := service.Login(context.Background(), LoginInput{
		Username: username,
		Password: password,
		Device: LoginDeviceInput{
			Name:         "unit-test-device",
			PublicKey:    publicKey,
			KeyAlgorithm: "RSA-OAEP-SHA-256",
		},
		Security: testSecurityContext(),
	})
	if err != nil {
		t.Fatalf("login user: %v", err)
	}
	return result
}

func TestAuthServiceRegisterDoesNotAutoLoginAndRejectsDuplicate(t *testing.T) {
	t.Parallel()
	service, _ := newTestAuthService(t)
	user := registerTestUser(t, service, "alex", "N0thEncountered!")
	if user.ID == "" || user.Username != "alex" {
		t.Fatalf("unexpected user: %+v", user)
	}
	if _, err := service.Register(context.Background(), RegisterInput{
		Username: "ALEX",
		Password: "N0thEncountered!",
		Consent:  ConsentInput{Accepted: true, PolicyVersion: "1.0"},
		Security: testSecurityContext(),
	}); !errors.Is(err, domain.ErrDuplicateUsername) {
		t.Fatalf("expected duplicate username, got %v", err)
	}
}

func TestAuthServiceLoginRefreshRotationAndReuseDetection(t *testing.T) {
	t.Parallel()
	service, _ := newTestAuthService(t)
	registerTestUser(t, service, "alex", "N0thEncountered!")
	first := loginTestUser(t, service, "alex", "N0thEncountered!", testDevicePublicKey(t))
	if first.RefreshToken == "" || first.AccessToken.Token == "" {
		t.Fatalf("expected access and refresh tokens")
	}

	second, err := service.Refresh(context.Background(), RefreshInput{RefreshToken: first.RefreshToken, Security: testSecurityContext()})
	if err != nil {
		t.Fatalf("refresh session: %v", err)
	}
	if second.RefreshToken == first.RefreshToken {
		t.Fatalf("expected refresh token rotation")
	}
	if _, err := service.Refresh(context.Background(), RefreshInput{RefreshToken: first.RefreshToken, Security: testSecurityContext()}); !errors.Is(err, domain.ErrRefreshTokenReused) {
		t.Fatalf("expected refresh token reuse error, got %v", err)
	}
	if _, err := service.Refresh(context.Background(), RefreshInput{RefreshToken: second.RefreshToken, Security: testSecurityContext()}); !errors.Is(err, domain.ErrInvalidToken) {
		t.Fatalf("expected session family to be revoked after reuse, got %v", err)
	}
}

func TestAuthServiceAuthenticateLogoutAndExistingDeviceLogin(t *testing.T) {
	t.Parallel()
	service, _ := newTestAuthService(t)
	registerTestUser(t, service, "alex", "N0thEncountered!")
	first := loginTestUser(t, service, "alex", "N0thEncountered!", testDevicePublicKey(t))

	authContext, err := service.AuthenticateAccessToken(context.Background(), first.AccessToken.Token)
	if err != nil {
		t.Fatalf("authenticate access token: %v", err)
	}
	if authContext.User.Username != "alex" || authContext.Device.ID != first.Device.ID {
		t.Fatalf("unexpected auth context: %+v", authContext)
	}

	second, err := service.Login(context.Background(), LoginInput{
		Username: "alex",
		Password: "N0thEncountered!",
		Device:   LoginDeviceInput{DeviceID: first.Device.ID},
		Security: testSecurityContext(),
	})
	if err != nil {
		t.Fatalf("login with existing device: %v", err)
	}
	if second.Device.ID != first.Device.ID {
		t.Fatalf("expected same device")
	}

	if err := service.Logout(context.Background(), authContext, testSecurityContext()); err != nil {
		t.Fatalf("logout: %v", err)
	}
	if _, err := service.AuthenticateAccessToken(context.Background(), first.AccessToken.Token); !errors.Is(err, domain.ErrInvalidToken) {
		t.Fatalf("expected logged out token to be invalid, got %v", err)
	}
}

func TestAuthServiceChangePasswordRevokesSessions(t *testing.T) {
	t.Parallel()
	service, _ := newTestAuthService(t)
	registerTestUser(t, service, "alex", "N0thEncountered!")
	login := loginTestUser(t, service, "alex", "N0thEncountered!", testDevicePublicKey(t))
	authContext, err := service.AuthenticateAccessToken(context.Background(), login.AccessToken.Token)
	if err != nil {
		t.Fatalf("authenticate before password change: %v", err)
	}
	if err := service.ChangePassword(context.Background(), ChangePasswordInput{
		UserID:          authContext.User.ID,
		Username:        authContext.User.Username,
		CurrentPassword: "N0thEncountered!",
		NewPassword:     "An0therStrong!",
		Security:        testSecurityContext(),
	}); err != nil {
		t.Fatalf("change password: %v", err)
	}
	if _, err := service.AuthenticateAccessToken(context.Background(), login.AccessToken.Token); !errors.Is(err, domain.ErrInvalidToken) {
		t.Fatalf("expected old session to be revoked, got %v", err)
	}
	if _, err := service.Login(context.Background(), LoginInput{
		Username: "alex",
		Password: "N0thEncountered!",
		Device:   LoginDeviceInput{DeviceID: login.Device.ID},
		Security: testSecurityContext(),
	}); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("expected old password to fail, got %v", err)
	}
	if _, err := service.Login(context.Background(), LoginInput{
		Username: "alex",
		Password: "An0therStrong!",
		Device:   LoginDeviceInput{DeviceID: login.Device.ID},
		Security: testSecurityContext(),
	}); err != nil {
		t.Fatalf("expected new password to work: %v", err)
	}
}

func TestAuthServiceDeviceLimit(t *testing.T) {
	t.Parallel()
	service, _ := newTestAuthService(t)
	registerTestUser(t, service, "alex", "N0thEncountered!")
	publicKey := testDevicePublicKey(t)
	for i := 0; i < 5; i++ {
		if _, err := service.Login(context.Background(), LoginInput{
			Username: "alex",
			Password: "N0thEncountered!",
			Device: LoginDeviceInput{
				Name:         "device",
				PublicKey:    publicKey,
				KeyAlgorithm: "RSA-OAEP-SHA-256",
			},
			Security: testSecurityContext(),
		}); err != nil {
			t.Fatalf("login device %d: %v", i, err)
		}
	}
	_, err := service.Login(context.Background(), LoginInput{
		Username: "alex",
		Password: "N0thEncountered!",
		Device: LoginDeviceInput{
			Name:         "sixth-device",
			PublicKey:    publicKey,
			KeyAlgorithm: "RSA-OAEP-SHA-256",
		},
		Security: testSecurityContext(),
	})
	if !errors.Is(err, domain.ErrDeviceLimitExceeded) {
		t.Fatalf("expected device limit error, got %v", err)
	}
}

func TestAuthServiceFailedLoginThrottle(t *testing.T) {
	t.Parallel()
	service, _ := newTestAuthService(t)
	registerTestUser(t, service, "alex", "N0thEncountered!")
	for i := 0; i < 5; i++ {
		_, err := service.Login(context.Background(), LoginInput{
			Username: "alex",
			Password: "WrongPassword1!",
			Device:   LoginDeviceInput{DeviceID: "00000000-0000-0000-0000-000000000000"},
			Security: testSecurityContext(),
		})
		if !errors.Is(err, domain.ErrInvalidCredentials) {
			t.Fatalf("expected invalid credentials on attempt %d, got %v", i, err)
		}
	}
	_, err := service.Login(context.Background(), LoginInput{
		Username: "alex",
		Password: "WrongPassword1!",
		Device:   LoginDeviceInput{DeviceID: "00000000-0000-0000-0000-000000000000"},
		Security: testSecurityContext(),
	})
	var rateLimited *domain.RateLimitedError
	if !errors.As(err, &rateLimited) {
		t.Fatalf("expected rate limited error, got %v", err)
	}
}

func TestRefreshTokenValueIsOpaqueAndHashedInRepository(t *testing.T) {
	t.Parallel()
	service, store := newTestAuthService(t)
	registerTestUser(t, service, "alex", "N0thEncountered!")
	login := loginTestUser(t, service, "alex", "N0thEncountered!", testDevicePublicKey(t))
	for hash := range store.refreshTokens {
		if strings.Contains(hash, login.RefreshToken) || hash == login.RefreshToken {
			t.Fatalf("raw refresh token must not be stored")
		}
		if len(hash) != 64 {
			t.Fatalf("expected sha256 hex token hash, got %q", hash)
		}
	}
}

func TestAuthAuditEventsDoNotContainSecrets(t *testing.T) {
	service, store := newTestAuthService(t)
	password := "N0thEncountered!"
	registerTestUser(t, service, "auditus", password)
	login := loginTestUser(t, service, "auditus", password, testDevicePublicKey(t))
	refreshed, err := service.Refresh(context.Background(), RefreshInput{RefreshToken: login.RefreshToken, Security: testSecurityContext()})
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if err := service.ChangePassword(context.Background(), ChangePasswordInput{UserID: refreshed.User.ID, Username: refreshed.User.Username, CurrentPassword: password, NewPassword: "N0thEncountered2!", Security: testSecurityContext()}); err != nil {
		t.Fatalf("change password: %v", err)
	}

	store.mu.Lock()
	events := append([]domain.AuditEventInput(nil), store.auditEvents...)
	store.mu.Unlock()
	if len(events) == 0 {
		t.Fatal("expected audit events")
	}
	for _, event := range events {
		serialized, err := json.Marshal(event)
		if err != nil {
			t.Fatalf("marshal audit event: %v", err)
		}
		text := string(serialized)
		for _, secret := range []string{password, "N0thEncountered2!", login.RefreshToken, refreshed.RefreshToken, login.AccessToken.Token, refreshed.AccessToken.Token} {
			if secret != "" && strings.Contains(text, secret) {
				t.Fatalf("audit event %s contains secret material", event.EventType)
			}
		}
		lower := strings.ToLower(text)
		for _, forbiddenKey := range []string{"password_hash", "private_key", "ciphertext"} {
			if strings.Contains(lower, forbiddenKey) {
				t.Fatalf("audit event %s contains forbidden field fragment %s", event.EventType, forbiddenKey)
			}
		}
	}
}
