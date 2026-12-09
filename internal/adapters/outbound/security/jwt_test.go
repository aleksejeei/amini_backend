package security

import (
	"errors"
	"testing"
	"time"

	"amini/internal/domain"
)

func TestJWTAccessTokenServiceRoundTrip(t *testing.T) {
	t.Parallel()
	service := NewJWTAccessTokenService("test-secret-test-secret-test-secret", 15*time.Minute)
	token, err := service.Issue("user-id", "session-id", "device-id")
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	claims, err := service.Parse(token.Token)
	if err != nil {
		t.Fatalf("parse token: %v", err)
	}
	if claims.UserID != "user-id" || claims.SessionID != "session-id" || claims.DeviceID != "device-id" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
	if claims.TokenID == "" {
		t.Fatalf("expected jti claim")
	}
}

func TestJWTAccessTokenServiceRejectsExpiredAndWrongSecret(t *testing.T) {
	t.Parallel()
	expiredService := NewJWTAccessTokenService("test-secret-test-secret-test-secret", -time.Second)
	expiredToken, err := expiredService.Issue("user-id", "session-id", "device-id")
	if err != nil {
		t.Fatalf("issue expired token: %v", err)
	}
	if _, err := expiredService.Parse(expiredToken.Token); !errors.Is(err, domain.ErrTokenExpired) {
		t.Fatalf("expected expired token error, got %v", err)
	}

	service := NewJWTAccessTokenService("test-secret-test-secret-test-secret", time.Minute)
	token, err := service.Issue("user-id", "session-id", "device-id")
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	wrongSecretService := NewJWTAccessTokenService("other-secret-other-secret-other", time.Minute)
	if _, err := wrongSecretService.Parse(token.Token); !errors.Is(err, domain.ErrInvalidToken) {
		t.Fatalf("expected invalid token error, got %v", err)
	}
}
