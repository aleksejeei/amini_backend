package httpapi

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"amini/internal/domain"
)

type userResponse struct {
	ID                   string    `json:"id"`
	Username             string    `json:"username"`
	Status               string    `json:"status"`
	Role                 string    `json:"role"`
	ConsentPolicyVersion string    `json:"consent_policy_version,omitempty"`
	ConsentAt            time.Time `json:"consent_at,omitempty"`
	CreatedAt            time.Time `json:"created_at"`
}

type publicUserResponse struct {
	ID        string    `json:"id"`
	Username  string    `json:"username"`
	CreatedAt time.Time `json:"created_at"`
}

type usersListResponse struct {
	Items      []publicUserResponse `json:"items"`
	NextCursor string               `json:"next_cursor,omitempty"`
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if !validUsernamePrefix(query) {
		writeValidationFailure(w, r, domain.NewValidationError("q", "contains unsupported characters"))
		return
	}

	limit := 50
	if rawLimit := r.URL.Query().Get("limit"); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed < 1 || parsed > 100 {
			writeValidationFailure(w, r, domain.NewValidationError("limit", "must be an integer between 1 and 100"))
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
	items := make([]publicUserResponse, 0, len(users))
	for _, user := range users {
		items = append(items, publicUserResponse{ID: user.ID, Username: user.Username, CreatedAt: user.CreatedAt})
	}
	writeJSON(w, http.StatusOK, usersListResponse{Items: items, NextCursor: nextCursor})
}

func (s *Server) handleGetMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"user": toUserResponse(currentAuth(r).User)})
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
	items := make([]deviceKeyResponse, 0, len(devices))
	for _, device := range devices {
		items = append(items, deviceKeyResponse{
			DeviceID:     device.ID,
			PublicKey:    device.PublicKey,
			KeyAlgorithm: device.KeyAlgorithm,
			Fingerprint:  device.KeyFingerprint,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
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

func toUserResponse(user domain.User) userResponse {
	return userResponse{
		ID:                   user.ID,
		Username:             user.Username,
		Status:               string(user.Status),
		Role:                 string(user.Role),
		ConsentPolicyVersion: user.ConsentPolicyVersion,
		ConsentAt:            user.ConsentAt,
		CreatedAt:            user.CreatedAt,
	}
}
