package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"amini/internal/application"
	"amini/internal/domain"
)

type userResponse struct {
	ID                 string     `json:"id"`
	Username           string     `json:"username"`
	DisplayName        string     `json:"display_name"`
	PublicKey          *string    `json:"public_key,omitempty"`
	PublicKeyUpdatedAt *time.Time `json:"public_key_updated_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	Online             bool       `json:"online"`
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	excludeUserID := user.ID
	if strings.EqualFold(r.URL.Query().Get("include_self"), "true") {
		excludeUserID = ""
	}

	users, err := s.users.ListUsers(r.Context(), excludeUserID)
	if err != nil {
		writeInternalError(w, s.logger, "list users", err)
		return
	}

	response := make([]userResponse, 0, len(users))
	for _, item := range users {
		response = append(response, s.toUserResponse(item))
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": response})
}

func (s *Server) handleGetMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"user": s.toUserResponse(currentUser(r))})
}

func (s *Server) handleSetPublicKey(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	var request struct {
		PublicKey string `json:"public_key"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must be valid JSON")
		return
	}

	updatedUser, err := s.users.SetPublicKey(r.Context(), application.SetPublicKeyInput{
		UserID:    user.ID,
		PublicKey: request.PublicKey,
	})
	if err != nil {
		switch {
		case writeValidationError(w, err):
		case errors.Is(err, domain.ErrUserNotFound):
			writeError(w, http.StatusNotFound, "user_not_found", "user was not found")
		default:
			writeInternalError(w, s.logger, "set public key", err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": s.toUserResponse(updatedUser)})
}

func (s *Server) handleGetPublicKey(w http.ResponseWriter, r *http.Request) {
	user, err := s.users.GetPublicKey(r.Context(), r.PathValue("userID"))
	if err != nil {
		switch {
		case writeValidationError(w, err):
		case errors.Is(err, domain.ErrUserNotFound):
			writeError(w, http.StatusNotFound, "user_not_found", "user was not found")
		default:
			writeInternalError(w, s.logger, "get user public key", err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":    user.ID,
		"public_key": user.PublicKey,
	})
}

func (s *Server) toUserResponse(user domain.User) userResponse {
	return userResponse{
		ID:                 user.ID,
		Username:           user.Username,
		DisplayName:        user.DisplayName,
		PublicKey:          user.PublicKey,
		PublicKeyUpdatedAt: user.PublicKeyUpdatedAt,
		CreatedAt:          user.CreatedAt,
		Online:             s.presence.IsUserOnline(user.ID),
	}
}
