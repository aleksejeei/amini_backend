package httpapi

import (
	"errors"
	"log/slog"
	"net/http"

	"amini/internal/domain"
)

func writeInternalError(w http.ResponseWriter, logger *slog.Logger, operation string, err error) {
	logger.Error(operation, slog.Any("error", err))
	writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
}

func writeValidationError(w http.ResponseWriter, err error) bool {
	var validationErr *domain.ValidationError
	if !errors.As(err, &validationErr) {
		return false
	}
	writeError(w, http.StatusBadRequest, validationErrorCode(validationErr.Field), validationErr.Error())
	return true
}

func validationErrorCode(field string) string {
	switch field {
	case "credentials":
		return "invalid_credentials"
	case "username":
		return "invalid_username"
	case "password":
		return "invalid_password"
	case "display_name":
		return "invalid_display_name"
	case "user_id", "to":
		return "invalid_user_id"
	case "public_key":
		return "invalid_public_key"
	case "title":
		return "invalid_title"
	case "member_ids":
		return "invalid_members"
	case "member_ids[]":
		return "invalid_member_id"
	case "chat_id":
		return "invalid_chat_id"
	case "message_id":
		return "invalid_message_id"
	case "limit":
		return "invalid_limit"
	case "before_seq", "after_seq":
		return "invalid_sequence"
	default:
		return "invalid_request"
	}
}
