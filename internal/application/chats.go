package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"amini/internal/domain"

	"github.com/google/uuid"
)

type ChatService struct {
	chats     domain.ChatRepository
	users     domain.UserRepository
	messages  domain.MessageRepository
	devices   domain.DeviceRepository
	audit     *AuditService
	publisher domain.RealtimePublisher
	events    *SyncEventService
}

func NewChatService(chats domain.ChatRepository, users domain.UserRepository, messages domain.MessageRepository, audit *AuditService, devices domain.DeviceRepository, events *SyncEventService, publisher domain.RealtimePublisher) *ChatService {
	return &ChatService{chats: chats, users: users, messages: messages, audit: audit, devices: devices, events: events, publisher: publisher}
}

func (s *ChatService) CreateDirectChat(ctx context.Context, creatorUserID, targetUserID string, securityContext domain.SecurityContext) (domain.ChatWithMembers, error) {
	if err := validateUUID(targetUserID, "to"); err != nil {
		return domain.ChatWithMembers{}, err
	}
	if creatorUserID == targetUserID {
		return domain.ChatWithMembers{}, domain.NewValidationError("to", "must be different from the current user")
	}
	target, err := s.users.GetUserByID(ctx, targetUserID)
	if err != nil {
		return domain.ChatWithMembers{}, err
	}
	if target.Status != domain.UserStatusActive {
		return domain.ChatWithMembers{}, domain.ErrUserNotFound
	}

	first, second := creatorUserID, targetUserID
	if second < first {
		first, second = second, first
	}
	chatID := domain.DirectChatID(first, second)
	if existing, err := s.chats.GetDirectChatByID(ctx, chatID); err == nil {
		return existing, nil
	} else if !errors.Is(err, domain.ErrChatNotFound) {
		return domain.ChatWithMembers{}, err
	}

	chat, err := s.chats.CreateDirectChat(ctx, domain.CreateDirectChatInput{
		ID:         chatID,
		CreatedBy:  creatorUserID,
		FirstUser:  first,
		SecondUser: second,
		CreatedAt:  time.Now().UTC(),
	})
	if err != nil {
		return domain.ChatWithMembers{}, err
	}
	actorUserID, actorDeviceID := auditActor(creatorUserID, "")
	_ = s.audit.Record(ctx, domain.AuditEventInput{
		ActorUserID: actorUserID, ActorDeviceID: actorDeviceID, EventType: "chat.direct_created",
		ObjectType: "chat", ObjectID: chat.Chat.ID, Result: AuditResultSuccess,
		SourceIP: securityContext.IP, UserAgent: securityContext.UserAgent, RequestID: securityContext.RequestID,
	})
	return chat, nil
}

func (s *ChatService) GetDirectChat(ctx context.Context, userID, targetUserID string) (domain.ChatWithMembers, error) {
	if err := validateUUID(targetUserID, "to"); err != nil {
		return domain.ChatWithMembers{}, err
	}
	first, second := userID, targetUserID
	if second < first {
		first, second = second, first
	}
	chat, err := s.chats.GetDirectChatByID(ctx, domain.DirectChatID(first, second))
	if err != nil {
		return domain.ChatWithMembers{}, err
	}
	for _, member := range chat.Members {
		if member.UserID == userID && member.LeftAt == nil {
			return chat, nil
		}
	}
	return domain.ChatWithMembers{}, domain.ErrNotChatMember
}

func (s *ChatService) ListChats(ctx context.Context, userID string) ([]domain.ChatSummary, error) {
	chats, err := s.chats.ListChatsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	summaries := make([]domain.ChatSummary, 0, len(chats))
	for _, chat := range chats {
		member, err := s.chats.GetChatMember(ctx, chat.ID, userID)
		if err != nil {
			return nil, err
		}
		unread, err := s.messages.CountUnreadMessagesInChat(ctx, chat.ID, userID)
		if err != nil {
			return nil, err
		}
		summaries = append(summaries, domain.ChatSummary{Chat: chat, UnreadCount: unread, NotificationsMuted: member.NotificationsMuted})
	}
	return summaries, nil
}

func (s *ChatService) GetChat(ctx context.Context, userID, chatID string) (domain.ChatWithMembers, error) {
	chatID = strings.TrimSpace(chatID)
	if err := validateChatID(chatID); err != nil {
		return domain.ChatWithMembers{}, err
	}
	return s.chats.GetChatForUser(ctx, chatID, userID)
}

func (s *ChatService) SetNotificationsMuted(ctx context.Context, userID, chatID string, muted bool) error {
	if err := validateChatID(strings.TrimSpace(chatID)); err != nil {
		return err
	}
	return s.chats.SetChatNotificationsMuted(ctx, chatID, userID, muted)
}

type GroupChatInput struct {
	Name      string
	MemberIDs []string
	Security  domain.SecurityContext
}

func (s *ChatService) CreateGroupChat(ctx context.Context, creatorUserID string, input GroupChatInput) (domain.ChatWithMembers, error) {
	title := strings.TrimSpace(input.Name)
	if title == "" || len([]rune(title)) > 100 {
		return domain.ChatWithMembers{}, domain.NewValidationError("name", "must contain 1-100 characters")
	}
	seen := map[string]bool{creatorUserID: true}
	members := make([]string, 0, len(input.MemberIDs))
	for _, userID := range input.MemberIDs {
		userID = strings.TrimSpace(userID)
		if err := validateUUID(userID, "member_ids"); err != nil {
			return domain.ChatWithMembers{}, err
		}
		if seen[userID] {
			continue
		}
		user, err := s.users.GetUserByID(ctx, userID)
		if err != nil {
			return domain.ChatWithMembers{}, err
		}
		if user.Status != domain.UserStatusActive {
			return domain.ChatWithMembers{}, domain.ErrUserNotFound
		}
		seen[userID] = true
		members = append(members, userID)
	}
	if len(members)+1 > 50 {
		return domain.ChatWithMembers{}, domain.NewValidationError("member_ids", "must contain at most 49 other members")
	}
	chat, err := s.chats.CreateGroupChat(ctx, domain.CreateGroupChatInput{ID: uuid.NewString(), Title: title, CreatedBy: creatorUserID, MemberIDs: members, CreatedAt: time.Now().UTC()})
	if err == nil {
		actorUserID, _ := auditActor(creatorUserID, "")
		_ = s.audit.Record(ctx, domain.AuditEventInput{ActorUserID: actorUserID, EventType: "chat.group_created", ObjectType: "chat", ObjectID: chat.Chat.ID, Result: AuditResultSuccess, SourceIP: input.Security.IP, UserAgent: input.Security.UserAgent, RequestID: input.Security.RequestID})
		s.publishGroupEvent(ctx, chat.Members, map[string]any{"chat_id": chat.Chat.ID, "action": "created", "name": title})
	}
	return chat, err
}

func (s *ChatService) ChangeMembership(ctx context.Context, actor domain.AuthContext, chatID, targetUserID, action string, role domain.ChatMemberRole, securityContext domain.SecurityContext) error {
	if err := validateChatID(strings.TrimSpace(chatID)); err != nil {
		return err
	}
	actorID := actor.User.ID
	chat, err := s.chats.GetChatForUser(ctx, chatID, actorID)
	if err != nil {
		return err
	}
	if chat.Chat.Type != domain.ChatTypeGroup {
		return domain.NewValidationError("chat_id", "must be a group chat")
	}
	var actorRole domain.ChatMemberRole
	var targetRole domain.ChatMemberRole
	for _, member := range chat.Members {
		if member.UserID == actorID {
			actorRole = member.Role
		}
		if member.UserID == targetUserID {
			targetRole = member.Role
		}
	}
	if actorRole != domain.ChatMemberRoleOwner && actorRole != domain.ChatMemberRoleAdmin {
		return domain.ErrAccessDenied
	}
	if targetRole == domain.ChatMemberRoleOwner && actorRole != domain.ChatMemberRoleOwner {
		return domain.ErrAccessDenied
	}
	now := time.Now().UTC()
	switch action {
	case "add":
		if targetRole != "" {
			return domain.ErrConflict
		}
		if len(chat.Members) >= 50 {
			return domain.NewValidationError("member_ids", "group member limit exceeded")
		}
		if err := validateUUID(targetUserID, "user_id"); err != nil {
			return err
		}
		if role != domain.ChatMemberRoleMember && role != domain.ChatMemberRoleAdmin {
			role = domain.ChatMemberRoleMember
		}
		if _, err := s.users.GetUserByID(ctx, targetUserID); err != nil {
			return err
		}
		err = s.chats.AddChatMember(ctx, chatID, targetUserID, actorID, role, now)
	case "remove":
		if targetRole == domain.ChatMemberRoleOwner {
			return domain.ErrAccessDenied
		}
		err = s.chats.RemoveChatMember(ctx, chatID, targetUserID, now)
	case "role":
		if actorRole != domain.ChatMemberRoleOwner || targetRole == domain.ChatMemberRoleOwner {
			return domain.ErrAccessDenied
		}
		if role != domain.ChatMemberRoleMember && role != domain.ChatMemberRoleAdmin {
			return domain.NewValidationError("role", "must be admin or member")
		}
		err = s.chats.ChangeChatMemberRole(ctx, chatID, targetUserID, role)
	default:
		return domain.NewValidationError("action", "is unsupported")
	}
	if err != nil {
		return err
	}
	updatedMembers, membersErr := s.chats.ListActiveMembers(ctx, chatID)
	if membersErr == nil {
		if action == "remove" {
			updatedMembers = append(updatedMembers, domain.ChatMember{ChatID: chatID, UserID: targetUserID})
		}
		s.publishGroupEvent(ctx, updatedMembers, map[string]any{"chat_id": chatID, "action": action, "user_id": targetUserID, "role": string(role)})
	}
	actorUserID, actorDeviceID := auditActor(actor.User.ID, actor.Device.ID)
	_ = s.audit.Record(ctx, domain.AuditEventInput{ActorUserID: actorUserID, ActorDeviceID: actorDeviceID, EventType: "chat.membership_changed", ObjectType: "chat", ObjectID: chatID, Result: AuditResultSuccess, SourceIP: securityContext.IP, UserAgent: securityContext.UserAgent, RequestID: securityContext.RequestID, Metadata: map[string]any{"action": action, "target_user_id": targetUserID, "role": string(role)}})
	return nil
}

func (s *ChatService) publishGroupEvent(ctx context.Context, members []domain.ChatMember, payload map[string]any) {
	deviceIDs := make([]string, 0)
	seen := make(map[string]bool)
	for _, member := range members {
		devices, err := s.devices.ListActiveDevicesByUser(ctx, member.UserID)
		if err != nil {
			continue
		}
		for _, device := range devices {
			if !seen[device.ID] {
				seen[device.ID] = true
				deviceIDs = append(deviceIDs, device.ID)
			}
		}
	}
	if s.events != nil {
		_ = s.events.PublishToDevices(ctx, deviceIDs, "group_updated", payload)
		return
	}
	if s.publisher == nil {
		return
	}
	for _, deviceID := range deviceIDs {
		s.publisher.PublishToDevice(deviceID, domain.RealtimeEvent{Type: "group_updated", Payload: payload})
	}
}
