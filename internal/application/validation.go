package application

import (
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"amini/internal/domain"

	"github.com/google/uuid"
)

var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{3,50}$`)

func normalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

func validateUsername(username string) error {
	violations := make([]domain.FieldViolation, 0, 2)
	if !usernamePattern.MatchString(username) {
		violations = append(violations, domain.FieldViolation{
			Field:  "username",
			Reason: "must be 3-50 characters and contain only Latin letters, digits, underscore, hyphen or dot",
		})
	} else if !strings.ContainsAny(username, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") {
		violations = append(violations, domain.FieldViolation{
			Field:  "username",
			Reason: "must contain at least one Latin letter",
		})
	}
	if len(violations) > 0 {
		return domain.NewValidationErrors(violations)
	}
	return nil
}

func validatePassword(password, username string, configuredDenylist []string) error {
	violations := make([]domain.FieldViolation, 0, 4)
	length := utf8.RuneCountInString(password)
	if length < 12 {
		violations = append(violations, domain.FieldViolation{Field: "password", Reason: "must contain at least 12 characters"})
	}
	if length > 128 {
		violations = append(violations, domain.FieldViolation{Field: "password", Reason: "must contain at most 128 characters"})
	}

	var lower, upper, digit, special bool
	for _, r := range password {
		switch {
		case unicode.IsLower(r):
			lower = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsDigit(r):
			digit = true
		case unicode.IsPunct(r) || unicode.IsSymbol(r):
			special = true
		}
	}
	categories := 0
	for _, present := range []bool{lower, upper, digit, special} {
		if present {
			categories++
		}
	}
	if categories < 3 {
		violations = append(violations, domain.FieldViolation{Field: "password", Reason: "must contain at least 3 of 4 categories: lowercase letters, uppercase letters, digits, special characters"})
	}
	if username != "" && strings.EqualFold(password, username) {
		violations = append(violations, domain.FieldViolation{Field: "password", Reason: "must not match username"})
	}
	if containsSimpleSequence(password) {
		violations = append(violations, domain.FieldViolation{Field: "password", Reason: "must not contain simple keyboard or alphanumeric sequences"})
	}
	if isCommonPassword(password, configuredDenylist) {
		violations = append(violations, domain.FieldViolation{Field: "password", Reason: "must not be a common password"})
	}
	if len(violations) > 0 {
		return domain.NewValidationErrors(violations)
	}
	return nil
}

func isCommonPassword(password string, configuredDenylist []string) bool {
	normalized := strings.ToLower(password)
	defaults := []string{
		"password123", "password1234", "qwerty123456", "qwerty12345",
		"123456789012", "123456789abc", "adminadmin12", "changeme1234",
		"letmein12345", "iloveyou1234", "welcome12345", "111111111111",
	}
	for _, item := range defaults {
		if normalized == item {
			return true
		}
	}
	for _, item := range configuredDenylist {
		item = strings.ToLower(strings.TrimSpace(item))
		if item != "" && normalized == item {
			return true
		}
	}
	return false
}

func containsSimpleSequence(password string) bool {
	lower := strings.ToLower(password)
	keyboardRows := []string{"qwertyuiop", "asdfghjkl", "zxcvbnm"}
	for _, row := range keyboardRows {
		for i := 0; i+4 <= len(row); i++ {
			pattern := row[i : i+4]
			if strings.Contains(lower, pattern) || strings.Contains(lower, reverseASCII(pattern)) {
				return true
			}
		}
	}

	runes := []rune(lower)
	for i := 0; i+3 < len(runes); i++ {
		a, b, c, d := runes[i], runes[i+1], runes[i+2], runes[i+3]
		if isAlphaNumeric(a) && isAlphaNumeric(b) && isAlphaNumeric(c) && isAlphaNumeric(d) {
			if b == a+1 && c == b+1 && d == c+1 {
				return true
			}
			if b == a-1 && c == b-1 && d == c-1 {
				return true
			}
		}
	}
	return false
}

func reverseASCII(value string) string {
	bytes := []byte(value)
	for left, right := 0, len(bytes)-1; left < right; left, right = left+1, right-1 {
		bytes[left], bytes[right] = bytes[right], bytes[left]
	}
	return string(bytes)
}

func isAlphaNumeric(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
}

func validateUUID(value, field string) error {
	if _, err := uuid.Parse(value); err != nil {
		return domain.NewValidationError(field, "must be a valid UUID")
	}
	return nil
}

func validateDeviceName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return domain.NewValidationError("device.name", "is required")
	}
	if utf8.RuneCountInString(name) > 128 {
		return domain.NewValidationError("device.name", "must contain at most 128 characters")
	}
	return nil
}

func validateRSAPublicKey(publicKey, algorithm string) (fingerprint string, err error) {
	if strings.TrimSpace(publicKey) == "" {
		return "", domain.NewValidationError("device.public_key", "is required")
	}
	if strings.TrimSpace(algorithm) == "" {
		return "", domain.NewValidationError("device.key_algorithm", "is required")
	}
	if algorithm != "RSA-OAEP-SHA-256" {
		return "", domain.NewValidationError("device.key_algorithm", "must be RSA-OAEP-SHA-256")
	}
	if len(publicKey) > 8192 {
		return "", domain.NewValidationError("device.public_key", "is too long")
	}
	der, decodeErr := base64.StdEncoding.DecodeString(strings.TrimSpace(publicKey))
	if decodeErr != nil {
		return "", domain.NewValidationError("device.public_key", "must be base64-encoded SPKI")
	}
	parsed, parseErr := x509.ParsePKIXPublicKey(der)
	if parseErr != nil {
		return "", domain.NewValidationError("device.public_key", "must be a valid SPKI public key")
	}
	rsaKey, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return "", domain.NewValidationError("device.public_key", "must contain an RSA public key")
	}
	if rsaKey.N.BitLen() < 2048 {
		return "", domain.NewValidationError("device.public_key", "RSA key must be at least 2048 bits")
	}
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:]), nil
}
