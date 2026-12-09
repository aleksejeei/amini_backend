package security

import (
	"strings"
	"testing"
)

func TestArgon2idPasswordHasher(t *testing.T) {
	t.Parallel()
	hasher := NewArgon2idPasswordHasher(8*1024, 1, 1)
	hash, err := hasher.Hash("N0thEncountered!")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$") {
		t.Fatalf("expected argon2id PHC hash, got %q", hash)
	}
	if strings.HasPrefix(hash, "$2a$") || strings.HasPrefix(hash, "$2b$") || strings.HasPrefix(hash, "$2y$") {
		t.Fatalf("bcrypt hash format is not allowed")
	}
	if !hasher.Compare(hash, "N0thEncountered!") {
		t.Fatalf("expected correct password to match")
	}
	if hasher.Compare(hash, "wrong-password") {
		t.Fatalf("expected wrong password not to match")
	}
	if hasher.Compare("malformed", "N0thEncountered!") {
		t.Fatalf("expected malformed hash not to match")
	}
}
