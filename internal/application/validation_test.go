package application

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"testing"

	"amini/internal/domain"
)

func TestValidateUsername(t *testing.T) {
	t.Parallel()
	valid := []string{"alex", "alex.petrov", "alex_01", "a-b.c_2"}
	for _, username := range valid {
		if err := validateUsername(username); err != nil {
			t.Fatalf("expected username %q to be valid: %v", username, err)
		}
	}

	invalid := []string{"ab", "123456", "сергей", "bad name", ""}
	for _, username := range invalid {
		if err := validateUsername(username); err == nil {
			t.Fatalf("expected username %q to be invalid", username)
		}
	}
}

func TestValidatePassword(t *testing.T) {
	t.Parallel()
	if err := validatePassword("N0thEncountered!", "alex", nil); err != nil {
		t.Fatalf("expected strong password to be valid: %v", err)
	}

	cases := []struct {
		name     string
		password string
		username string
		denylist []string
	}{
		{name: "too short", password: "Aa1!", username: "alex"},
		{name: "too few categories", password: "abcdefghijkl", username: "alex"},
		{name: "username as password", password: "AlexPetrov99", username: "alexpetrov99"},
		{name: "simple sequence", password: "Abcd1234!xyz", username: "alex"},
		{name: "keyboard sequence", password: "Qwerty12345!", username: "alex"},
		{name: "configured denylist", password: "N0thEncountered!", username: "alex", denylist: []string{"n0thencountered!"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validatePassword(tc.password, tc.username, tc.denylist)
			if err == nil {
				t.Fatalf("expected password to be invalid")
			}
			var validationErr *domain.ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("expected validation error, got %T", err)
			}
		})
	}
}

func TestValidateRSAPublicKey(t *testing.T) {
	t.Parallel()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatalf("marshal public key: %v", err)
	}
	encoded := base64.StdEncoding.EncodeToString(der)
	fingerprint, err := validateRSAPublicKey(encoded, "RSA-OAEP-SHA-256")
	if err != nil {
		t.Fatalf("expected public key to be valid: %v", err)
	}
	if len(fingerprint) != 64 {
		t.Fatalf("expected sha256 fingerprint hex length 64, got %d", len(fingerprint))
	}

	if _, err := validateRSAPublicKey(encoded, "RSA-OAEP"); err == nil {
		t.Fatalf("expected wrong algorithm to be rejected")
	}
	if _, err := validateRSAPublicKey("not-base64", "RSA-OAEP-SHA-256"); err == nil {
		t.Fatalf("expected malformed public key to be rejected")
	}
}
