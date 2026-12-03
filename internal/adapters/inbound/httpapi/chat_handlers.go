package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"amini/internal/application"
	"amini/internal/domain"
)

func (s *Server) handleCreateDirectChat(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	var request struct {
		UserID string `json:"user_id"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must be valid JSON")
		return
	}

	chat, created, err := s.chats.CreateDirectChat(r.Context(), user.ID, request.UserID)
	if err != nil {
		switch {
		case writeValidationError(w, err):
		case errors.Is(err, domain.ErrUserNotFound):
			writeError(w, http.StatusNotFound, "user_not_found", "user was not found")
		default:
			writeInternalError(w, s.logger, "create direct chat", err)
		}
		return
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{"chat": chat, "created": created})
}

func (s *Server) handleCreateGroupChat(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	var request struct {
		Title     string   `json:"title"`
		MemberIDs []string `json:"member_ids"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must be valid JSON")
		return
	}

	chat, err := s.chats.CreateGroupChat(r.Context(), user.ID, request.Title, request.MemberIDs)
	if err != nil {
		switch {
		case writeValidationError(w, err):
		case errors.Is(err, domain.ErrUserNotFound):
			writeError(w, http.StatusNotFound, "user_not_found", "member user was not found")
		default:
			writeInternalError(w, s.logger, "create group chat", err)
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"chat": chat})
}

func (s *Server) handleListChats(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	chats, err := s.chats.ListChats(r.Context(), user.ID)
	if err != nil {
		writeInternalError(w, s.logger, "list chats", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chats": chats})
}

func (s *Server) handleGetChat(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	chat, err := s.chats.GetChat(r.Context(), r.PathValue("chatID"), user.ID)
	if err != nil {
		s.writeChatError(w, "get chat", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chat": chat})
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	chatID := r.PathValue("chatID")
	if err := application.ValidateUUID(chatID, "chat_id"); err != nil {
		writeValidationError(w, err)
		return
	}
	limit, ok := parseLimitQuery(w, r, 50, 200)
	if !ok {
		return
	}
	beforeSeq, ok := parseSeqQuery(w, r, "before_seq", 0)
	if !ok {
		return
	}

	page, err := s.messages.ListMessagesBefore(r.Context(), chatID, user.ID, beforeSeq, limit)
	if err != nil {
		s.writeChatError(w, "list messages", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"chat_id":    chatID,
		"messages":   page.Messages,
		"before_seq": page.BeforeSeq,
		"limit":      page.Limit,
		"has_more":   page.HasMore,
	})
}

func (s *Server) handleSyncChat(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	chatID := r.PathValue("chatID")
	if err := application.ValidateUUID(chatID, "chat_id"); err != nil {
		writeValidationError(w, err)
		return
	}
	limit, ok := parseLimitQuery(w, r, 100, 500)
	if !ok {
		return
	}
	afterSeq, ok := parseSeqQuery(w, r, "after_seq", 0)
	if !ok {
		return
	}

	response, err := s.messages.SyncChat(r.Context(), chatID, user.ID, afterSeq, limit)
	if err != nil {
		s.writeChatError(w, "sync chat", err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	otherUserID := strings.TrimSpace(r.URL.Query().Get("to"))
	if err := application.ValidateUUID(otherUserID, "to"); err != nil {
		writeValidationError(w, err)
		return
	}
	limit, ok := parseLimitQuery(w, r, 50, 200)
	if !ok {
		return
	}
	beforeSeq, ok := parseSeqQuery(w, r, "before_seq", 0)
	if !ok {
		return
	}

	history, err := s.messages.DirectHistory(r.Context(), user.ID, otherUserID, beforeSeq, limit)
	if err != nil {
		s.writeChatError(w, "get direct chat history", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"chat":       history.Chat,
		"messages":   history.Messages,
		"before_seq": history.BeforeSeq,
		"limit":      history.Limit,
		"has_more":   history.HasMore,
	})
}

func (s *Server) writeChatError(w http.ResponseWriter, operation string, err error) {
	switch {
	case writeValidationError(w, err):
	case errors.Is(err, domain.ErrChatNotFound):
		writeError(w, http.StatusNotFound, "chat_not_found", "chat was not found")
	case errors.Is(err, domain.ErrNotChatMember):
		writeError(w, http.StatusForbidden, "not_chat_member", "current user is not a chat member")
	default:
		writeInternalError(w, s.logger, operation, err)
	}
}

func parseLimitQuery(w http.ResponseWriter, r *http.Request, defaultLimit, maxLimit int) (int, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("limit"))
	if raw == "" {
		return defaultLimit, true
	}
	limit, err := strconv.Atoi(raw)
	if err != nil || limit <= 0 || limit > maxLimit {
		writeError(w, http.StatusBadRequest, "invalid_limit", "limit must be a positive integer not greater than "+strconv.Itoa(maxLimit))
		return 0, false
	}
	return limit, true
}

func parseSeqQuery(w http.ResponseWriter, r *http.Request, name string, defaultValue int64) (int64, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return defaultValue, true
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		writeError(w, http.StatusBadRequest, "invalid_sequence", name+" must be a non-negative integer")
		return 0, false
	}
	return value, true
}
