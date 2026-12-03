package application

import (
	"regexp"
	"strings"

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
	if len(password) < 8 {
		return domain.NewValidationError("password", "password must contain at least 8 characters")
	}
	if len(password) > 256 {
		return domain.NewValidationError("password", "password is too long")
	}
	return nil
}

func normalizeDisplayName(displayName, username string) (string, error) {
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		displayName = username
	}
	if len(displayName) > 128 {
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
