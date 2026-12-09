package httpapi

import (
	"errors"
	"net/http"
	"time"

	"amini/internal/application"
	"amini/internal/domain"
)

type createChatRequest struct {
	Type   string `json:"type"`
	UserID string `json:"user_id"`
}

type chatResponse struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	Title     *string   `json:"title,omitempty"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	Members   []string  `json:"members,omitempty"`
}

func (s *Server) handleCreateChat(w http.ResponseWriter, r *http.Request) {
	var request createChatRequest
	if err := decodeJSON(w, r, &request, s.config.MaxJSONBodyBytes); err != nil {
		writeDecodeError(w, r, err)
		return
	}
	if request.Type == "" {
		request.Type = "direct"
	}
	if request.Type != "direct" {
		writeValidationFailure(w, r, domain.NewValidationError("type", "must be direct in the current implementation"))
		return
	}
	authContext := currentAuth(r)
	chat, err := s.chats.CreateDirectChat(r.Context(), authContext.User.ID, request.UserID, securityContext(r, s.config.TrustProxyHeaders))
	if err != nil {
		s.writeChatError(w, r, err, "create direct chat")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"chat": toChatResponse(chat)})
}

func (s *Server) handleListChats(w http.ResponseWriter, r *http.Request) {
	chats, err := s.chats.ListChats(r.Context(), currentAuth(r).User.ID)
	if err != nil {
		writeInternalError(w, r, s.logger, "list chats", err)
		return
	}
	items := make([]chatResponse, 0, len(chats))
	for _, chat := range chats {
		items = append(items, chatResponse{ID: chat.ID, Type: string(chat.Type), Title: chat.Title, CreatedBy: chat.CreatedBy, CreatedAt: chat.CreatedAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleGetChat(w http.ResponseWriter, r *http.Request) {
	chat, err := s.chats.GetChat(r.Context(), currentAuth(r).User.ID, r.PathValue("chatID"))
	if err != nil {
		s.writeChatError(w, r, err, "get chat")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chat": toChatResponse(chat)})
}

func (s *Server) writeChatError(w http.ResponseWriter, r *http.Request, err error, operation string) {
	switch {
	case writeValidationError(w, r, err):
	case errors.Is(err, domain.ErrUserNotFound), errors.Is(err, domain.ErrChatNotFound), errors.Is(err, domain.ErrNotChatMember):
		writeError(w, r, http.StatusNotFound, "RESOURCE_NOT_FOUND", "chat or user was not found")
	default:
		writeInternalError(w, r, s.logger, operation, err)
	}
}

func toChatResponse(chat domain.ChatWithMembers) chatResponse {
	members := make([]string, 0, len(chat.Members))
	for _, member := range chat.Members {
		members = append(members, member.UserID)
	}
	return chatResponse{ID: chat.Chat.ID, Type: string(chat.Chat.Type), Title: chat.Chat.Title, CreatedBy: chat.Chat.CreatedBy, CreatedAt: chat.Chat.CreatedAt, Members: members}
}

var _ = application.SendMessageInput{}
