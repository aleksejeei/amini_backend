package httpapi

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"amini/internal/domain"
)

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if !validUsernamePrefix(query) {
		writeValidationFailure(w, r, domain.NewValidationError("q", "contains unsupported characters"))
		return
	}

	limit := 50
	if rawLimit := r.URL.Query().Get("limit"); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed < 1 || parsed > 50 {
			writeValidationFailure(w, r, domain.NewValidationError("limit", "must be an integer between 1 and 50"))
			return
		}
		limit = parsed
	}

	cursor := ""
	if rawCursor := r.URL.Query().Get("cursor"); rawCursor != "" {
		decoded, err := base64.RawURLEncoding.DecodeString(rawCursor)
		if err != nil || len(decoded) == 0 || len(decoded) > 50 {
			writeValidationFailure(w, r, domain.NewValidationError("cursor", "is invalid"))
			return
		}
		cursor = string(decoded)
	}

	users, err := s.users.SearchUsers(r.Context(), query, cursor, limit+1)
	if err != nil {
		writeInternalError(w, r, s.logger, "search users", err)
		return
	}

	nextCursor := ""
	if len(users) > limit {
		last := users[limit-1]
		nextCursor = base64.RawURLEncoding.EncodeToString([]byte(last.UsernameNormalized))
		users = users[:limit]
	}
	items := make([]map[string]any, 0, len(users))
	for _, user := range users {
		items = append(items, map[string]any{
			"id":         user.ID,
			"username":   user.Username,
			"online":     user.Online,
			"created_at": unixMillisHTTP(user.CreatedAt),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nextCursor})
}

func (s *Server) handleGetUserKeys(w http.ResponseWriter, r *http.Request) {
	devices, err := s.devices.ListActiveKeys(r.Context(), r.PathValue("userID"))
	if err != nil {
		switch {
		case writeValidationError(w, r, err):
		case errors.Is(err, domain.ErrUserNotFound):
			writeError(w, r, http.StatusNotFound, "RESOURCE_NOT_FOUND", "user was not found")
		default:
			writeInternalError(w, r, s.logger, "list user keys", err)
		}
		return
	}
	items := make([]map[string]any, 0, len(devices))
	for _, device := range devices {
		items = append(items, map[string]any{
			"device_id":   device.ID,
			"pubkey":      device.PublicKey,
			"fingerprint": device.Fingerprint,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"user_id": r.PathValue("userID"), "devices": items})
}

func validUsernamePrefix(value string) bool {
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			continue
		}
		return false
	}
	return len(value) <= 50
}
