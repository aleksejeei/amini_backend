package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"amini/internal/auth"
	"amini/internal/domain"
	"amini/internal/store"
)

type credentialsRequest struct {
	Username    string `json:"username"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
}

type authResponse struct {
	User      domain.User `json:"user"`
	Token     string      `json:"token"`
	TokenType string      `json:"token_type"`
	ExpiresAt time.Time   `json:"expires_at"`
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var request credentialsRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must be valid JSON")
		return
	}

	request.Username = strings.TrimSpace(request.Username)
	if err := validateUsername(request.Username); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_username", err.Error())
		return
	}
	if err := validatePassword(request.Password); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_password", err.Error())
		return
	}
	displayName, err := normalizeDisplayName(request.DisplayName, request.Username)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_display_name", err.Error())
		return
	}

	passwordHash, err := auth.HashPassword(request.Password)
	if err != nil {
		s.writeInternalError(w, "hash password", err)
		return
	}

	user, err := s.store.CreateUser(r.Context(), request.Username, passwordHash, displayName)
	if err != nil {
		if errors.Is(err, store.ErrDuplicateUsername) {
			writeError(w, http.StatusConflict, "username_taken", "username is already registered")
			return
		}
		s.writeInternalError(w, "create user", err)
		return
	}

	token, err := s.tokens.Issue(user.ID)
	if err != nil {
		s.writeInternalError(w, "issue token", err)
		return
	}
	writeJSON(w, http.StatusCreated, authResponse{
		User:      user,
		Token:     token.Token,
		TokenType: token.TokenType,
		ExpiresAt: token.ExpiresAt,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var request credentialsRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must be valid JSON")
		return
	}
	request.Username = strings.TrimSpace(request.Username)
	if request.Username == "" || request.Password == "" {
		writeError(w, http.StatusBadRequest, "invalid_credentials", "username and password are required")
		return
	}

	authUser, err := s.store.GetAuthUserByUsername(r.Context(), request.Username)
	if err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			writeError(w, http.StatusNotFound, "user_not_found", "user was not found")
			return
		}
		s.writeInternalError(w, "load user", err)
		return
	}
	if !auth.CheckPassword(authUser.PasswordHash, request.Password) {
		writeError(w, http.StatusUnauthorized, "invalid_password", "password is incorrect")
		return
	}

	token, err := s.tokens.Issue(authUser.ID)
	if err != nil {
		s.writeInternalError(w, "issue token", err)
		return
	}
	writeJSON(w, http.StatusOK, authResponse{
		User:      authUser.User,
		Token:     token.Token,
		TokenType: token.TokenType,
		ExpiresAt: token.ExpiresAt,
	})
}
