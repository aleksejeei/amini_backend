package application

import (
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"amini/internal/domain"

	"github.com/google/uuid"
)

var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{3,50}$`)
var directChatIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func unixMillis(value time.Time) int64 {
	return value.UnixNano() / int64(time.Millisecond)
}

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
	violations := make([]domain.FieldViolation, 0, 3)
	length := utf8.RuneCountInString(password)
	if length < 10 {
		violations = append(violations, domain.FieldViolation{Field: "password", Reason: "must contain at least 10 characters"})
	}
	if length > 64 {
		violations = append(violations, domain.FieldViolation{Field: "password", Reason: "must contain at most 64 characters"})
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
		"password", "password1", "password123", "qwerty1234", "qwerty12345",
		"1234567890", "123456789abc", "adminadmin", "changeme123", "letmein1234",
		"iloveyou123", "welcome123", "1111111111",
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

func validateChatID(value string) error {
	if validateUUID(value, "chat_id") == nil || directChatIDPattern.MatchString(value) {
		return nil
	}
	return domain.NewValidationError("chat_id", "must be a group UUID or deterministic direct chat id")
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

func validateRSAPublicKey(publicKey string) (fingerprint string, err error) {
	if strings.TrimSpace(publicKey) == "" {
		return "", domain.NewValidationError("pubkey", "is required")
	}
	if len(publicKey) > 8192 {
		return "", domain.NewValidationError("pubkey", "is too long")
	}
	der, decodeErr := base64.StdEncoding.DecodeString(strings.TrimSpace(publicKey))
	if decodeErr != nil {
		return "", domain.NewValidationError("pubkey", "must be base64-encoded SPKI")
	}
	parsed, parseErr := x509.ParsePKIXPublicKey(der)
	if parseErr != nil {
		return "", domain.NewValidationError("pubkey", "must be a valid SPKI public key")
	}
	rsaKey, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return "", domain.NewValidationError("pubkey", "must contain an RSA public key")
	}
	bitLength := rsaKey.N.BitLen()
	if bitLength != 2048 && bitLength != 3072 {
		return "", domain.NewValidationError("pubkey", "RSA key must be 2048 or 3072 bits")
	}
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:]), nil
}

func validateBase64Field(value, field string, maxDecodedBytes int) error {
	if strings.TrimSpace(value) == "" {
		return domain.NewValidationError(field, "is required")
	}
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return domain.NewValidationError(field, "must be canonical base64")
	}
	if maxDecodedBytes > 0 && len(decoded) > maxDecodedBytes {
		return domain.NewValidationError(field, "decoded size is too large")
	}
	return nil
}

func validateIV(value string) error {
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(decoded) != 12 {
		return domain.NewValidationError("iv", "must be base64-encoded 96-bit nonce")
	}
	return nil
}
