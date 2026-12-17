package httpapi

import (
	"errors"
	"net/http"

	"amini/internal/application"
	"amini/internal/domain"
)

type createGroupRequest struct {
	Name      string   `json:"name"`
	MemberIDs []string `json:"member_ids"`
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	var request createGroupRequest
	if err := decodeJSON(w, r, &request, s.config.MaxJSONBodyBytes); err != nil {
		writeDecodeError(w, r, err)
		return
	}
	authContext := currentAuth(r)
	chat, err := s.chats.CreateGroupChat(r.Context(), authContext.User.ID, application.GroupChatInput{Name: request.Name, MemberIDs: request.MemberIDs, Security: securityContext(r, s.config.TrustProxyHeaders)})
	if err != nil {
		s.writeChatError(w, r, err, "create group chat")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"chat_id": chat.Chat.ID})
}

func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request) {
	chats, err := s.chats.ListChats(r.Context(), currentAuth(r).User.ID)
	if err != nil {
		writeInternalError(w, r, s.logger, "list groups", err)
		return
	}
	items := make([]map[string]any, 0, len(chats))
	for _, item := range chats {
		if item.Chat.Type != domain.ChatTypeGroup {
			continue
		}
		items = append(items, map[string]any{
			"id": item.Chat.ID, "type": string(item.Chat.Type), "title": item.Chat.Title,
			"created_by": item.Chat.CreatedBy, "created_at": unixMillisHTTP(item.Chat.CreatedAt),
			"unread_count": item.UnreadCount, "notifications_muted": item.NotificationsMuted,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleGetGroup(w http.ResponseWriter, r *http.Request) {
	chat, err := s.chats.GetChat(r.Context(), currentAuth(r).User.ID, r.PathValue("chatID"))
	if err != nil {
		s.writeChatError(w, r, err, "get group")
		return
	}
	if chat.Chat.Type != domain.ChatTypeGroup {
		writeError(w, r, http.StatusNotFound, "RESOURCE_NOT_FOUND", "group was not found")
		return
	}
	writeJSON(w, http.StatusOK, toChatResponse(chat))
}

func (s *Server) handleListChats(w http.ResponseWriter, r *http.Request) {
	chats, err := s.chats.ListChats(r.Context(), currentAuth(r).User.ID)
	if err != nil {
		writeInternalError(w, r, s.logger, "list chats", err)
		return
	}
	items := make([]map[string]any, 0, len(chats))
	for _, item := range chats {
		items = append(items, map[string]any{
			"id":                  item.Chat.ID,
			"type":                string(item.Chat.Type),
			"title":               item.Chat.Title,
			"created_by":          item.Chat.CreatedBy,
			"created_at":          unixMillisHTTP(item.Chat.CreatedAt),
			"unread_count":        item.UnreadCount,
			"notifications_muted": item.NotificationsMuted,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleGetChat(w http.ResponseWriter, r *http.Request) {
	chat, err := s.chats.GetChat(r.Context(), currentAuth(r).User.ID, r.PathValue("chatID"))
	if err != nil {
		s.writeChatError(w, r, err, "get chat")
		return
	}
	writeJSON(w, http.StatusOK, toChatResponse(chat))
}

type chatNotificationsRequest struct {
	Muted *bool `json:"muted"`
}

func (s *Server) handleSetChatNotifications(w http.ResponseWriter, r *http.Request) {
	var request chatNotificationsRequest
	if err := decodeJSON(w, r, &request, s.config.MaxJSONBodyBytes); err != nil {
		writeDecodeError(w, r, err)
		return
	}
	if request.Muted == nil {
		writeValidationFailure(w, r, domain.NewValidationError("muted", "is required"))
		return
	}
	if err := s.chats.SetNotificationsMuted(r.Context(), currentAuth(r).User.ID, r.PathValue("chatID"), *request.Muted); err != nil {
		s.writeChatError(w, r, err, "set chat notifications")
		return
	}
	writeNoContent(w)
}

type membershipRequest struct {
	UserID string `json:"user_id"`
	Role   string `json:"role"`
}

func validChatRole(role string) bool { return role == "member" || role == "admin" }

func (s *Server) handleAddGroupMember(w http.ResponseWriter, r *http.Request) {
	var request membershipRequest
	if err := decodeJSON(w, r, &request, s.config.MaxJSONBodyBytes); err != nil {
		writeDecodeError(w, r, err)
		return
	}
	role := request.Role
	if role == "" {
		role = "member"
	}
	if !validChatRole(role) {
		writeValidationFailure(w, r, domain.NewValidationError("role", "must be member or admin"))
		return
	}
	if err := s.chats.ChangeMembership(r.Context(), currentAuth(r), r.PathValue("chatID"), request.UserID, "add", domain.ChatMemberRole(role), securityContext(r, s.config.TrustProxyHeaders)); err != nil {
		s.writeChatError(w, r, err, "add group member")
		return
	}
	writeNoContent(w)
}

func (s *Server) handleRemoveGroupMember(w http.ResponseWriter, r *http.Request) {
	if err := s.chats.ChangeMembership(r.Context(), currentAuth(r), r.PathValue("chatID"), r.PathValue("userID"), "remove", domain.ChatMemberRoleMember, securityContext(r, s.config.TrustProxyHeaders)); err != nil {
		s.writeChatError(w, r, err, "remove group member")
		return
	}
	writeNoContent(w)
}

func (s *Server) handleChangeGroupMemberRole(w http.ResponseWriter, r *http.Request) {
	var request membershipRequest
	if err := decodeJSON(w, r, &request, s.config.MaxJSONBodyBytes); err != nil {
		writeDecodeError(w, r, err)
		return
	}
	if !validChatRole(request.Role) {
		writeValidationFailure(w, r, domain.NewValidationError("role", "must be member or admin"))
		return
	}
	if err := s.chats.ChangeMembership(r.Context(), currentAuth(r), r.PathValue("chatID"), r.PathValue("userID"), "role", domain.ChatMemberRole(request.Role), securityContext(r, s.config.TrustProxyHeaders)); err != nil {
		s.writeChatError(w, r, err, "change group member role")
		return
	}
	writeNoContent(w)
}

func (s *Server) writeChatError(w http.ResponseWriter, r *http.Request, err error, operation string) {
	switch {
	case writeValidationError(w, r, err):
	case errors.Is(err, domain.ErrAccessDenied):
		writeError(w, r, http.StatusForbidden, "ACCESS_DENIED", "operation is not allowed")
	case errors.Is(err, domain.ErrConflict):
		writeError(w, r, http.StatusConflict, "CONFLICT", "group member already exists")
	case errors.Is(err, domain.ErrUserNotFound), errors.Is(err, domain.ErrChatNotFound), errors.Is(err, domain.ErrNotChatMember):
		writeError(w, r, http.StatusNotFound, "RESOURCE_NOT_FOUND", "chat or user was not found")
	default:
		writeInternalError(w, r, s.logger, operation, err)
	}
}

func toChatResponse(chat domain.ChatWithMembers) map[string]any {
	members := make([]map[string]any, 0, len(chat.Members))
	for _, member := range chat.Members {
		members = append(members, map[string]any{
			"user_id":             member.UserID,
			"role":                string(member.Role),
			"joined_at":           unixMillisHTTP(member.JoinedAt),
			"visible_from_seq":    member.VisibleFromSeq,
			"last_read_seq":       member.LastReadSeq,
			"notifications_muted": member.NotificationsMuted,
		})
	}
	return map[string]any{
		"id":         chat.Chat.ID,
		"type":       string(chat.Chat.Type),
		"title":      chat.Chat.Title,
		"created_by": chat.Chat.CreatedBy,
		"created_at": unixMillisHTTP(chat.Chat.CreatedAt),
		"members":    members,
	}
}
