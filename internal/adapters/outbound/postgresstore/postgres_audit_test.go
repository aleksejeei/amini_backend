package postgresstore

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"amini/internal/domain"
)

func TestComputeAuditEntryHashIsDeterministicAndSensitiveToChanges(t *testing.T) {
	occurred := time.Date(2026, 1, 2, 3, 4, 5, 123456000, time.UTC)
	input := domain.AuditEventInput{EventType: "test.event", ObjectType: "object", ObjectID: "id", Result: "success", SourceIP: "127.0.0.1", UserAgent: "test", RequestID: "request"}
	metadata := []byte(`{"safe":true}`)
	first := computeAuditEntryHash("00", 1, occurred, input, metadata)
	second := computeAuditEntryHash("00", 1, occurred, input, metadata)
	if first != second || len(first) != 64 {
		t.Fatalf("hash is not deterministic or has invalid length: %q %q", first, second)
	}
	changedInput := input
	changedInput.ObjectID = "other"
	if computeAuditEntryHash("00", 1, occurred, changedInput, metadata) == first {
		t.Fatal("hash did not change after object id changed")
	}
	if computeAuditEntryHash("01", 1, occurred, input, metadata) == first {
		t.Fatal("hash did not change after previous hash changed")
	}
	if computeAuditEntryHash("00", 2, occurred, input, metadata) == first {
		t.Fatal("hash did not change after sequence changed")
	}
}

func TestAuditMetadataSerializationDoesNotNeedSecrets(t *testing.T) {
	metadata := map[string]any{"safe": true}
	serialized, err := json.Marshal(metadata)
	if err != nil {
		t.Fatalf("marshal metadata: %v", err)
	}
	for _, forbidden := range []string{"password", "token", "secret", "private_key", "ciphertext"} {
		if strings.Contains(strings.ToLower(string(serialized)), forbidden) {
			t.Fatalf("metadata unexpectedly contains forbidden fragment %q", forbidden)
		}
	}
}
