package application

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestGenerateRefreshTokenUsesOpaqueRandomTokenAndStoresOnlySHA256Digest(t *testing.T) {
	token, digest, err := generateRefreshToken()
	if err != nil {
		t.Fatalf("generate refresh token: %v", err)
	}
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != 32 {
		t.Fatalf("refresh token must be base64url 32-byte random value: len=%d err=%v", len(decoded), err)
	}
	if len(digest) != 64 || strings.Contains(digest, token) || digest == token {
		t.Fatalf("refresh token digest must be a distinct SHA-256 hex value")
	}
	other, otherDigest, err := generateRefreshToken()
	if err != nil {
		t.Fatalf("generate second refresh token: %v", err)
	}
	if token == other || digest == otherDigest {
		t.Fatal("refresh tokens must be unique")
	}
}

func TestValidateDeviceNameContract(t *testing.T) {
	if err := validateDeviceName("Aleksey Laptop"); err != nil {
		t.Fatalf("expected normal device name to be valid: %v", err)
	}
	for _, invalid := range []string{"", strings.Repeat("x", 129)} {
		if err := validateDeviceName(invalid); err == nil {
			t.Fatalf("expected device name %q to be invalid", invalid)
		}
	}
}
