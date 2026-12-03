package domain

import (
	"context"
	"encoding/json"
)

type CreateMessageInput struct {
	ChatID          string
	SenderID        string
	ClientMessageID *string
	ContentType     string
	Payload         string
	Encryption      json.RawMessage
	KeyEnvelopes    []MessageKeyEnvelope
}

type UserRepository interface {
	CreateUser(ctx context.Context, username, passwordHash, displayName string) (User, error)
	GetAuthUserByUsername(ctx context.Context, username string) (AuthUser, error)
	GetUserByID(ctx context.Context, userID string) (User, error)
	ListUsers(ctx context.Context, excludeUserID string) ([]User, error)
	SetUserPublicKey(ctx context.Context, userID, publicKey string) (User, error)
}

type ChatRepository interface {
	CreateDirectChat(ctx context.Context, creatorID, otherUserID string) (Chat, bool, error)
	GetDirectChat(ctx context.Context, firstUserID, secondUserID string) (Chat, error)
	CreateGroupChat(ctx context.Context, creatorID, title string, memberIDs []string) (Chat, error)
	GetChatForUser(ctx context.Context, chatID, userID string) (Chat, error)
	ListChatsForUser(ctx context.Context, userID string) ([]ChatSummary, error)
	ListChatMembers(ctx context.Context, chatID string) ([]ChatMember, error)
	IsChatMember(ctx context.Context, chatID, userID string) (bool, error)
}

type MessageRepository interface {
	CreateMessage(ctx context.Context, input CreateMessageInput) (Message, bool, error)
	GetMessage(ctx context.Context, messageID string) (Message, error)
	ListMessagesAfter(ctx context.Context, chatID, userID string, afterSeq int64, limit int) ([]Message, error)
	ListMessagesBefore(ctx context.Context, chatID, userID string, beforeSeq int64, limit int) ([]Message, error)
	ListMessagesPendingDelivery(ctx context.Context, userID string, limit int) ([]Message, error)
	LatestSeq(ctx context.Context, chatID string) (int64, error)
	UpsertReceipt(ctx context.Context, messageID, userID, status string) (MessageReceipt, error)
}

type PasswordHasher interface {
	Hash(password string) (string, error)
	Compare(hash, password string) bool
}

type TokenProvider interface {
	Issue(userID string) (AuthToken, error)
	Parse(token string) (string, error)
}

type PresenceProvider interface {
	IsUserOnline(userID string) bool
}

type RealtimePublisher interface {
	PublishChatCreated(chat Chat, memberIDs []string)
	PublishMessage(message Message, memberIDs []string, excludeSessionID string) []string
	PublishReceiptUpdate(chatID string, receipt MessageReceipt, memberIDs []string)
	PublishPublicKeyUpdated(user User, excludeSessionID string)
}
