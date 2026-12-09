package httpapi

import (
	"errors"
	"log/slog"
	"net/http"

	"amini/internal/domain"
)

func writeInternalError(w http.ResponseWriter, r *http.Request, logger *slog.Logger, operation string, err error) {
	logger.Error(operation, slog.Any("error", err), slog.String("request_id", requestIDFromContext(r.Context())))
	writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "internal server error")
}

func writeValidationError(w http.ResponseWriter, r *http.Request, err error) bool {
	var validationErr *domain.ValidationError
	if !errors.As(err, &validationErr) {
		return false
	}
	writeValidationFailure(w, r, validationErr)
	return true
}
