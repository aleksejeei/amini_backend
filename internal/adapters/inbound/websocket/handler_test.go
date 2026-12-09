package websocket

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"amini/internal/domain"
)

func TestSanitizedErrorEventDoesNotLeakInternalError(t *testing.T) {
	internal := errors.New("pq: duplicate key value violates database constraint")
	event := sanitizedErrorEvent("MESSAGE_REJECTED", internal)
	payload, err := json.Marshal(event.Payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if strings.Contains(string(payload), "pq:") || strings.Contains(string(payload), "constraint") {
		t.Fatalf("internal database error leaked into websocket event: %s", payload)
	}
}

func TestSanitizedErrorEventCategories(t *testing.T) {
	validation := sanitizedErrorEvent("MESSAGE_REJECTED", domain.NewValidationError("ciphertext", "is invalid"))
	payload := validation.Payload.(errorPayload)
	if payload.Message != "request validation failed" {
		t.Fatalf("unexpected validation message: %q", payload.Message)
	}
	access := sanitizedErrorEvent("READ_REJECTED", domain.ErrAccessDenied)
	if access.Payload.(errorPayload).Message != "access denied" {
		t.Fatalf("unexpected access message: %#v", access.Payload)
	}
}
