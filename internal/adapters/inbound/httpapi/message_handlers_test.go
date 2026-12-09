package httpapi

import (
	"encoding/base64"
	"strconv"
	"testing"
)

func TestParseHistoryCursor(t *testing.T) {
	cursor := base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(42, 10)))
	parsed, err := parseHistoryCursor(cursor)
	if err != nil || parsed != 42 {
		t.Fatalf("valid cursor parsed=%d err=%v", parsed, err)
	}
	for _, invalid := range []string{"not-base64", base64.RawURLEncoding.EncodeToString([]byte("-1")), base64.RawURLEncoding.EncodeToString([]byte("abc"))} {
		if _, err := parseHistoryCursor(invalid); err == nil {
			t.Fatalf("invalid cursor %q accepted", invalid)
		}
	}
}
