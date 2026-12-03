package application

import (
	"context"
	"strings"
	"unicode/utf8"

	"amini/internal/domain"
)

type ChatService struct {
	users    domain.UserRepository
	chats    domain.ChatRepository
	realtime domain.RealtimePublisher
}

func NewChatService(users domain.UserRepository, chats domain.ChatRepository, realtime domain.RealtimePublisher) *ChatService {
	return &ChatService{
		users:    users,
		chats:    chats,
		realtime: realtime,
	}
}

func (s *ChatService) CreateDirectChat(ctx context.Context, creatorID, otherUserID string) (domain.Chat, bool, error) {
	if err := ValidateUUID(otherUserID, "user_id"); err != nil {
		return domain.Chat{}, false, err
	}
	if otherUserID == creatorID {
		return domain.Chat{}, false, domain.NewValidationError("user_id", "direct chat cannot be created with yourself")
	}
	if _, err := s.users.GetUserByID(ctx, otherUserID); err != nil {
		return domain.Chat{}, false, err
	}

	chat, created, err := s.chats.CreateDirectChat(ctx, creatorID, otherUserID)
	if err != nil {
		return domain.Chat{}, false, err
	}
	if created {
		s.publishChatCreated(chat)
	}
	return chat, created, nil
}

func (s *ChatService) CreateGroupChat(ctx context.Context, creatorID, title string, memberIDs []string) (domain.Chat, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return domain.Chat{}, domain.NewValidationError("title", "title is required")
	}
	if utf8.RuneCountInString(title) > 128 {
		return domain.Chat{}, domain.NewValidationError("title", "title must contain at most 128 characters")
	}
	if len(memberIDs) > 100 {
		return domain.Chat{}, domain.NewValidationError("member_ids", "member_ids must contain at most 100 users")
	}

	uniqueMembers := make([]string, 0, len(memberIDs))
	seen := map[string]bool{creatorID: true}
	for _, memberID := range memberIDs {
		if err := ValidateUUID(memberID, "member_ids[]"); err != nil {
			return domain.Chat{}, err
		}
		if seen[memberID] {
			continue
		}
		seen[memberID] = true
		if _, err := s.users.GetUserByID(ctx, memberID); err != nil {
			return domain.Chat{}, err
		}
		uniqueMembers = append(uniqueMembers, memberID)
	}

	chat, err := s.chats.CreateGroupChat(ctx, creatorID, title, uniqueMembers)
	if err != nil {
		return domain.Chat{}, err
	}
	s.publishChatCreated(chat)
	return chat, nil
}

func (s *ChatService) ListChats(ctx context.Context, userID string) ([]domain.ChatSummary, error) {
	return s.chats.ListChatsForUser(ctx, userID)
}

func (s *ChatService) GetChat(ctx context.Context, chatID, userID string) (domain.Chat, error) {
	if err := ValidateUUID(chatID, "chat_id"); err != nil {
		return domain.Chat{}, err
	}
	return s.chats.GetChatForUser(ctx, chatID, userID)
}

func (s *ChatService) publishChatCreated(chat domain.Chat) {
	memberIDs := make([]string, 0, len(chat.Members))
	for _, member := range chat.Members {
		memberIDs = append(memberIDs, member.UserID)
	}
	s.realtime.PublishChatCreated(chat, memberIDs)
}
