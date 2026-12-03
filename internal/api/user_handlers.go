package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"amini/internal/domain"
	"amini/internal/store"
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

	users, err := s.store.ListUsers(r.Context(), excludeUserID)
	if err != nil {
		s.writeInternalError(w, "list users", err)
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
	request.PublicKey = strings.TrimSpace(request.PublicKey)
	if request.PublicKey == "" {
		writeError(w, http.StatusBadRequest, "invalid_public_key", "public_key is required")
		return
	}
	if len(request.PublicKey) > 16384 {
		writeError(w, http.StatusBadRequest, "invalid_public_key", "public_key is too long")
		return
	}

	updatedUser, err := s.store.SetUserPublicKey(r.Context(), user.ID, request.PublicKey)
	if err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			writeError(w, http.StatusNotFound, "user_not_found", "user was not found")
			return
		}
		s.writeInternalError(w, "set public key", err)
		return
	}
	s.hub.BroadcastAll(newWSOutbound(wsEventPublicKey, "", map[string]any{
		"user_id":    updatedUser.ID,
		"public_key": updatedUser.PublicKey,
	}), nil)
	writeJSON(w, http.StatusOK, map[string]any{"user": s.toUserResponse(updatedUser)})
}

func (s *Server) handleGetPublicKey(w http.ResponseWriter, r *http.Request) {
	userID := r.PathValue("userID")
	if err := validateUUID(userID, "user_id"); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_user_id", err.Error())
		return
	}
	user, err := s.store.GetUserByID(r.Context(), userID)
	if err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			writeError(w, http.StatusNotFound, "user_not_found", "user was not found")
			return
		}
		s.writeInternalError(w, "get user public key", err)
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
		Online:             s.hub.IsOnline(user.ID),
	}
}
