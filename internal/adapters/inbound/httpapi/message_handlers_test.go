package httpapi

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestParseBeforeCursor(t *testing.T) {
	messageID := uuid.NewString()
	cursor := base64.RawURLEncoding.EncodeToString([]byte("42:" + messageID))
	at, id, err := parseBeforeCursor(cursor)
	if err != nil || id != messageID || at.UnixMilli() != 42 {
		t.Fatalf("valid cursor at=%v id=%q err=%v", at, id, err)
	}
	if _, id, err := parseBeforeCursor("42"); err != nil || id == "" {
		t.Fatalf("numeric before cursor must be accepted: id=%q err=%v", id, err)
	}
	for _, invalid := range []string{"not-base64", base64.RawURLEncoding.EncodeToString([]byte("-1:" + messageID)), base64.RawURLEncoding.EncodeToString([]byte("abc"))} {
		if _, _, err := parseBeforeCursor(invalid); err == nil {
			t.Fatalf("invalid cursor %q accepted", invalid)
		}
	}
}

func TestBeforeCursorPreservesSubMillisecondTime(t *testing.T) {
	messageID := uuid.NewString()
	exact := time.UnixMilli(1735689600466).UTC().Add(700 * time.Microsecond)
	at, id, err := parseBeforeCursor(encodeBeforeCursor(exact, messageID))
	if err != nil {
		t.Fatalf("parse encoded cursor: %v", err)
	}
	if id != messageID {
		t.Fatalf("id=%q, want %q", id, messageID)
	}
	if !at.Equal(exact) {
		t.Fatalf("cursor time=%v, want exact %v (sub-millisecond precision must survive the round trip)", at, exact)
	}
}

func TestParseBeforeCursorRejectsMalformedV2(t *testing.T) {
	messageID := uuid.NewString()
	for _, invalid := range []string{
		base64.RawURLEncoding.EncodeToString([]byte("2:abc")),
		base64.RawURLEncoding.EncodeToString([]byte("2:-1:" + messageID)),
		base64.RawURLEncoding.EncodeToString([]byte("2:42:not-a-uuid")),
	} {
		if _, _, err := parseBeforeCursor(invalid); err == nil {
			t.Fatalf("invalid v2 cursor %q accepted", invalid)
		}
	}
}
