package api

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

type validationError struct {
	message string
}

func (e *validationError) Error() string {
	return e.message
}

func newValidationError(format string, args ...any) *validationError {
	return &validationError{message: fmt.Sprintf(format, args...)}
}

var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{3,32}$`)

func validateUsername(username string) error {
	if !usernamePattern.MatchString(username) {
		return newValidationError("username must be 3-32 characters and contain only letters, digits, underscore, dot or hyphen")
	}
	return nil
}

func validatePassword(password string) error {
	if len(password) < 8 {
		return newValidationError("password must contain at least 8 characters")
	}
	if len(password) > 256 {
		return newValidationError("password is too long")
	}
	return nil
}

func normalizeDisplayName(displayName, username string) (string, error) {
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		displayName = username
	}
	if len(displayName) > 128 {
		return "", newValidationError("display_name must contain at most 128 characters")
	}
	return displayName, nil
}

func validateUUID(value, fieldName string) error {
	if _, err := uuid.Parse(value); err != nil {
		return newValidationError("%s must be a valid UUID", fieldName)
	}
	return nil
}
