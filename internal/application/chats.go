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
	chats domain.ChatRepository
	users domain.UserRepository
	audit *AuditService
}

func NewChatService(chats domain.ChatRepository, users domain.UserRepository, audit *AuditService) *ChatService {
	return &ChatService{chats: chats, users: users, audit: audit}
}

func (s *ChatService) CreateDirectChat(ctx context.Context, creatorUserID, targetUserID string, securityContext domain.SecurityContext) (domain.ChatWithMembers, error) {
	if err := validateUUID(targetUserID, "user_id"); err != nil {
		return domain.ChatWithMembers{}, err
	}
	if creatorUserID == targetUserID {
		return domain.ChatWithMembers{}, domain.NewValidationError("user_id", "must be different from the current user")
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
	directKey := domain.DirectChatKey(first, second)
	if existing, err := s.chats.GetDirectChatByKey(ctx, directKey); err == nil {
		return existing, nil
	} else if !errors.Is(err, domain.ErrChatNotFound) {
		return domain.ChatWithMembers{}, err
	}

	chat, err := s.chats.CreateDirectChat(ctx, domain.CreateDirectChatInput{
		ID:         uuid.NewString(),
		DirectKey:  directKey,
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

func (s *ChatService) ListChats(ctx context.Context, userID string) ([]domain.Chat, error) {
	return s.chats.ListChatsByUser(ctx, userID)
}

func (s *ChatService) GetChat(ctx context.Context, userID, chatID string) (domain.ChatWithMembers, error) {
	if err := validateUUID(strings.TrimSpace(chatID), "chat_id"); err != nil {
		return domain.ChatWithMembers{}, err
	}
	return s.chats.GetChatForUser(ctx, chatID, userID)
}
