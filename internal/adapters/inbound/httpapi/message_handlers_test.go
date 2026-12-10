package httpapi

import (
	"encoding/base64"
	"testing"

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
