package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"amini/internal/domain"
	"amini/internal/store"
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
	if err := validateUUID(request.UserID, "user_id"); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_user_id", err.Error())
		return
	}
	if request.UserID == user.ID {
		writeError(w, http.StatusBadRequest, "invalid_user_id", "direct chat cannot be created with yourself")
		return
	}
	if _, err := s.store.GetUserByID(r.Context(), request.UserID); err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			writeError(w, http.StatusNotFound, "user_not_found", "user was not found")
			return
		}
		s.writeInternalError(w, "load direct chat user", err)
		return
	}

	chat, created, err := s.store.CreateDirectChat(r.Context(), user.ID, request.UserID)
	if err != nil {
		s.writeInternalError(w, "create direct chat", err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
		s.publishNewChat(chat)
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
	request.Title = strings.TrimSpace(request.Title)
	if request.Title == "" {
		writeError(w, http.StatusBadRequest, "invalid_title", "title is required")
		return
	}
	if len(request.Title) > 128 {
		writeError(w, http.StatusBadRequest, "invalid_title", "title must contain at most 128 characters")
		return
	}
	if len(request.MemberIDs) > 100 {
		writeError(w, http.StatusBadRequest, "invalid_members", "member_ids must contain at most 100 users")
		return
	}

	uniqueMembers := make([]string, 0, len(request.MemberIDs))
	seen := map[string]bool{user.ID: true}
	for _, memberID := range request.MemberIDs {
		if err := validateUUID(memberID, "member_ids[]"); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_member_id", err.Error())
			return
		}
		if seen[memberID] {
			continue
		}
		seen[memberID] = true
		if _, err := s.store.GetUserByID(r.Context(), memberID); err != nil {
			if errors.Is(err, store.ErrUserNotFound) {
				writeError(w, http.StatusNotFound, "user_not_found", "member user was not found")
				return
			}
			s.writeInternalError(w, "load group member", err)
			return
		}
		uniqueMembers = append(uniqueMembers, memberID)
	}

	chat, err := s.store.CreateGroupChat(r.Context(), user.ID, request.Title, uniqueMembers)
	if err != nil {
		s.writeInternalError(w, "create group chat", err)
		return
	}
	s.publishNewChat(chat)
	writeJSON(w, http.StatusCreated, map[string]any{"chat": chat})
}

func (s *Server) handleListChats(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	chats, err := s.store.ListChatsForUser(r.Context(), user.ID)
	if err != nil {
		s.writeInternalError(w, "list chats", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chats": chats})
}

func (s *Server) handleGetChat(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	chatID := r.PathValue("chatID")
	if err := validateUUID(chatID, "chat_id"); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_chat_id", err.Error())
		return
	}
	chat, err := s.store.GetChatForUser(r.Context(), chatID, user.ID)
	if err != nil {
		s.writeChatStoreError(w, "get chat", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chat": chat})
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	chatID := r.PathValue("chatID")
	if err := validateUUID(chatID, "chat_id"); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_chat_id", err.Error())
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

	messages, err := s.store.ListMessagesBefore(r.Context(), chatID, user.ID, beforeSeq, limit+1)
	if err != nil {
		s.writeChatStoreError(w, "list messages", err)
		return
	}
	hasMore := len(messages) > limit
	if hasMore {
		messages = messages[len(messages)-limit:]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"chat_id":    chatID,
		"messages":   messages,
		"before_seq": beforeSeq,
		"limit":      limit,
		"has_more":   hasMore,
	})
}

func (s *Server) handleSyncChat(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	chatID := r.PathValue("chatID")
	if err := validateUUID(chatID, "chat_id"); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_chat_id", err.Error())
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

	response, err := s.buildChatSync(r.Context(), chatID, user.ID, afterSeq, limit)
	if err != nil {
		s.writeChatStoreError(w, "sync chat", err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	otherUserID := strings.TrimSpace(r.URL.Query().Get("to"))
	if err := validateUUID(otherUserID, "to"); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_user_id", err.Error())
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

	var chat *domain.Chat
	messages := make([]domain.Message, 0)
	hasMore := false
	foundChat, err := s.store.GetDirectChat(r.Context(), user.ID, otherUserID)
	if err != nil {
		if !errors.Is(err, store.ErrChatNotFound) && !errors.Is(err, store.ErrNotChatMember) {
			s.writeInternalError(w, "get direct chat history", err)
			return
		}
	} else {
		chat = &foundChat
		messages, err = s.store.ListMessagesBefore(r.Context(), foundChat.ID, user.ID, beforeSeq, limit+1)
		if err != nil {
			s.writeChatStoreError(w, "list direct chat history", err)
			return
		}
		hasMore = len(messages) > limit
		if hasMore {
			messages = messages[len(messages)-limit:]
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"chat":       chat,
		"messages":   messages,
		"before_seq": beforeSeq,
		"limit":      limit,
		"has_more":   hasMore,
	})
}

func (s *Server) writeChatStoreError(w http.ResponseWriter, operation string, err error) {
	switch {
	case errors.Is(err, store.ErrChatNotFound):
		writeError(w, http.StatusNotFound, "chat_not_found", "chat was not found")
	case errors.Is(err, store.ErrNotChatMember):
		writeError(w, http.StatusForbidden, "not_chat_member", "current user is not a chat member")
	default:
		s.writeInternalError(w, operation, err)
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
