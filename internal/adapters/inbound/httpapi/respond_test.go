package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecodeJSONRejectsUnknownFields(t *testing.T) {
	type request struct {
		Name string `json:"name"`
	}
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"ok","unexpected":true}`))
	w := httptest.NewRecorder()
	var dst request
	if err := decodeJSON(w, r, &dst, 1024); err == nil {
		t.Fatal("unknown JSON field was accepted")
	}
}

func TestDecodeJSONRejectsSecondDocument(t *testing.T) {
	type request struct {
		Name string `json:"name"`
	}
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"ok"} {}`))
	w := httptest.NewRecorder()
	var dst request
	if err := decodeJSON(w, r, &dst, 1024); err == nil {
		t.Fatal("second JSON document was accepted")
	}
}
