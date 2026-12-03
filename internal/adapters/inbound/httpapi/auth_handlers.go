package httpapi

import (
	"errors"
	"net/http"
	"time"

	"amini/internal/application"
	"amini/internal/domain"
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

	result, err := s.auth.Register(r.Context(), application.RegisterInput{
		Username:    request.Username,
		Password:    request.Password,
		DisplayName: request.DisplayName,
	})
	if err != nil {
		switch {
		case writeValidationError(w, err):
		case errors.Is(err, domain.ErrDuplicateUsername):
			writeError(w, http.StatusConflict, "username_taken", "username is already registered")
		default:
			writeInternalError(w, s.logger, "register user", err)
		}
		return
	}

	writeJSON(w, http.StatusCreated, authResponse{
		User:      result.User,
		Token:     result.Token.Token,
		TokenType: result.Token.TokenType,
		ExpiresAt: result.Token.ExpiresAt,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var request credentialsRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must be valid JSON")
		return
	}

	result, err := s.auth.Login(r.Context(), application.LoginInput{
		Username: request.Username,
		Password: request.Password,
	})
	if err != nil {
		switch {
		case writeValidationError(w, err):
		case errors.Is(err, domain.ErrUserNotFound):
			writeError(w, http.StatusNotFound, "user_not_found", "user was not found")
		case errors.Is(err, domain.ErrInvalidPassword):
			writeError(w, http.StatusUnauthorized, "invalid_password", "password is incorrect")
		default:
			writeInternalError(w, s.logger, "login user", err)
		}
		return
	}

	writeJSON(w, http.StatusOK, authResponse{
		User:      result.User,
		Token:     result.Token.Token,
		TokenType: result.Token.TokenType,
		ExpiresAt: result.Token.ExpiresAt,
	})
}
