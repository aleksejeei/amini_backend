package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrDuplicateUsername    = errors.New("username already exists")
	ErrUserNotFound         = errors.New("user not found")
	ErrDeviceNotFound       = errors.New("device not found")
	ErrDeviceLimitExceeded  = errors.New("active device limit exceeded")
	ErrDeviceRevoked        = errors.New("device revoked")
	ErrSessionNotFound      = errors.New("session not found")
	ErrInvalidCredentials   = errors.New("invalid credentials")
	ErrInvalidToken         = errors.New("invalid token")
	ErrTokenExpired         = errors.New("token expired")
	ErrRefreshTokenExpired  = errors.New("refresh token expired")
	ErrRefreshTokenReused   = errors.New("refresh token reused")
	ErrAccessDenied         = errors.New("access denied")
	ErrUserInactive         = errors.New("user is not active")
	ErrAccountBlocked       = errors.New("account blocked or deleted")
	ErrConflict             = errors.New("conflict")
	ErrChatNotFound         = errors.New("chat not found")
	ErrNotChatMember        = errors.New("user is not a chat member")
	ErrMessageNotFound      = errors.New("message not found")
	ErrMessageTooLong       = errors.New("message too long")
	ErrKeyMismatch          = errors.New("key envelopes do not match active participant devices")
	ErrFileNotFound         = errors.New("file not found")
	ErrFileTooLarge         = errors.New("file too large")
	ErrUnsupportedFileType  = errors.New("unsupported file type")
	ErrKeyBackupNotFound    = errors.New("key backup not found")
	ErrPushSubscriptionGone = errors.New("push subscription gone")
)

type FieldViolation struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

type ValidationError struct {
	Violations []FieldViolation
}

func (e *ValidationError) Error() string {
	if len(e.Violations) == 0 {
		return "validation failed"
	}
	parts := make([]string, 0, len(e.Violations))
	for _, violation := range e.Violations {
		parts = append(parts, violation.Field+": "+violation.Reason)
	}
	return strings.Join(parts, "; ")
}

func NewValidationError(field, format string, args ...any) *ValidationError {
	return &ValidationError{Violations: []FieldViolation{{
		Field:  field,
		Reason: fmt.Sprintf(format, args...),
	}}}
}

func NewValidationErrors(violations []FieldViolation) *ValidationError {
	return &ValidationError{Violations: violations}
}

type RateLimitedError struct {
	RetryAfter time.Duration
}

func (e *RateLimitedError) Error() string {
	return "rate limited"
}

type RefreshTokenReuseError struct {
	UserID    string
	DeviceID  string
	SessionID string
}

func (e *RefreshTokenReuseError) Error() string {
	return "refresh token reused"
}

func (e *RefreshTokenReuseError) Is(target error) bool {
	return target == ErrRefreshTokenReused
}
