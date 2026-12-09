package config

import "testing"

func TestValidateAllowedOrigins(t *testing.T) {
	valid := []string{"https://chat.example.com", "http://localhost:3000"}
	if err := validateAllowedOrigins(valid, false); err != nil {
		t.Fatalf("valid development origins rejected: %v", err)
	}
	if err := validateAllowedOrigins([]string{"https://chat.example.com"}, true); err != nil {
		t.Fatalf("valid production origin rejected: %v", err)
	}
	invalid := [][]string{
		{"*"},
		{"chat.example.com"},
		{"ftp://chat.example.com"},
		{"https://user@example.com"},
		{"https://example.com/path"},
		{"https://example.com?query=1"},
	}
	for _, values := range invalid {
		if err := validateAllowedOrigins(values, false); err == nil {
			t.Errorf("invalid origin %v accepted", values)
		}
	}
	if err := validateAllowedOrigins([]string{"http://chat.example.com"}, true); err == nil {
		t.Fatal("non-localhost http origin accepted in production")
	}
}
