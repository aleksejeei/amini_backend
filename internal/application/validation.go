package application

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"amini/internal/domain"

	"github.com/google/uuid"
)

var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{3,32}$`)

func validateUsername(username string) error {
	if !usernamePattern.MatchString(username) {
		return domain.NewValidationError("username", "username must be 3-32 characters and contain only letters, digits, underscore, dot or hyphen")
	}
	return nil
}

func validatePassword(password string) error {
	if utf8.RuneCountInString(password) < 8 {
		return domain.NewValidationError("password", "password must contain at least 8 characters")
	}
	if len(password) > 72 {
		return domain.NewValidationError("password", "password must contain at most 72 bytes")
	}
	return nil
}

func normalizeDisplayName(displayName, username string) (string, error) {
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		displayName = username
	}
	if utf8.RuneCountInString(displayName) > 128 {
		return "", domain.NewValidationError("display_name", "display_name must contain at most 128 characters")
	}
	return displayName, nil
}

func ValidateUUID(value, fieldName string) error {
	if _, err := uuid.Parse(value); err != nil {
		return domain.NewValidationError(fieldName, "%s must be a valid UUID", fieldName)
	}
	return nil
}
