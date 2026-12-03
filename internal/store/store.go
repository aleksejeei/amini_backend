package store

import (
	"context"
	"encoding/json"
	"errors"

	"amini/internal/domain"
)

var (
	ErrDuplicateUsername = errors.New("username already exists")
	ErrUserNotFound      = errors.New("user not found")
	ErrChatNotFound      = errors.New("chat not found")
	ErrNotChatMember     = errors.New("user is not a chat member")
	ErrMessageNotFound   = errors.New("message not found")
	ErrReceiptNotFound   = errors.New("message recipient not found")
)

type CreateMessageInput struct {
	ChatID          string
	SenderID        string
	ClientMessageID *string
	ContentType     string
	Payload         string
	Encryption      json.RawMessage
	KeyEnvelopes    []domain.MessageKeyEnvelope
}

type Store interface {
	Migrate(ctx context.Context) error
	Close()

	CreateUser(ctx context.Context, username, passwordHash, displayName string) (domain.User, error)
	GetAuthUserByUsername(ctx context.Context, username string) (domain.AuthUser, error)
	GetUserByID(ctx context.Context, userID string) (domain.User, error)
	ListUsers(ctx context.Context, excludeUserID string) ([]domain.User, error)
	SetUserPublicKey(ctx context.Context, userID, publicKey string) (domain.User, error)

	CreateDirectChat(ctx context.Context, creatorID, otherUserID string) (domain.Chat, bool, error)
	GetDirectChat(ctx context.Context, firstUserID, secondUserID string) (domain.Chat, error)
	CreateGroupChat(ctx context.Context, creatorID, title string, memberIDs []string) (domain.Chat, error)
	GetChatForUser(ctx context.Context, chatID, userID string) (domain.Chat, error)
	ListChatsForUser(ctx context.Context, userID string) ([]domain.ChatSummary, error)
	ListChatMembers(ctx context.Context, chatID string) ([]domain.ChatMember, error)
	IsChatMember(ctx context.Context, chatID, userID string) (bool, error)

	CreateMessage(ctx context.Context, input CreateMessageInput) (domain.Message, bool, error)
	GetMessage(ctx context.Context, messageID string) (domain.Message, error)
	ListMessagesAfter(ctx context.Context, chatID, userID string, afterSeq int64, limit int) ([]domain.Message, error)
	ListMessagesBefore(ctx context.Context, chatID, userID string, beforeSeq int64, limit int) ([]domain.Message, error)
	ListMessagesPendingDelivery(ctx context.Context, userID string, limit int) ([]domain.Message, error)
	LatestSeq(ctx context.Context, chatID string) (int64, error)
	UpsertReceipt(ctx context.Context, messageID, userID, status string) (domain.MessageReceipt, error)
}
