package domain

import (
	"errors"
	"fmt"
)

var (
	ErrDuplicateUsername = errors.New("username already exists")
	ErrUserNotFound      = errors.New("user not found")
	ErrChatNotFound      = errors.New("chat not found")
	ErrNotChatMember     = errors.New("user is not a chat member")
	ErrMessageNotFound   = errors.New("message not found")
	ErrReceiptNotFound   = errors.New("message recipient not found")
	ErrInvalidPassword   = errors.New("password is incorrect")
	ErrInvalidToken      = errors.New("invalid token")
	ErrTokenUserNotFound = errors.New("token user no longer exists")
)

type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	return e.Message
}

func NewValidationError(field, format string, args ...any) *ValidationError {
	return &ValidationError{
		Field:   field,
		Message: fmt.Sprintf(format, args...),
	}
}
