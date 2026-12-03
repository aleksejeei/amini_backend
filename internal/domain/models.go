package domain

import (
	"encoding/json"
	"time"
)

type User struct {
	ID                 string     `json:"id"`
	Username           string     `json:"username"`
	DisplayName        string     `json:"display_name"`
	PublicKey          *string    `json:"public_key,omitempty"`
	PublicKeyUpdatedAt *time.Time `json:"public_key_updated_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
}

type AuthUser struct {
	User
	PasswordHash string
}

type AuthToken struct {
	Token     string
	TokenType string
	ExpiresAt time.Time
}

type ChatType string

const (
	ChatTypeDirect ChatType = "direct"
	ChatTypeGroup  ChatType = "group"
)

type ChatMember struct {
	UserID      string    `json:"user_id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	Role        string    `json:"role"`
	JoinedAt    time.Time `json:"joined_at"`
	LastReadSeq int64     `json:"last_read_seq"`
}

type Chat struct {
	ID        string       `json:"id"`
	Type      ChatType     `json:"type"`
	Title     *string      `json:"title,omitempty"`
	CreatedBy string       `json:"created_by"`
	CreatedAt time.Time    `json:"created_at"`
	Members   []ChatMember `json:"members"`
}

type ChatSummary struct {
	ID          string       `json:"id"`
	Type        ChatType     `json:"type"`
	Title       *string      `json:"title,omitempty"`
	CreatedBy   string       `json:"created_by"`
	CreatedAt   time.Time    `json:"created_at"`
	Members     []ChatMember `json:"members"`
	LastMessage *Message     `json:"last_message,omitempty"`
	UnreadCount int          `json:"unread_count"`
}

type Message struct {
	ID              string               `json:"id"`
	ChatID          string               `json:"chat_id"`
	SenderID        string               `json:"sender_id"`
	ClientMessageID *string              `json:"client_message_id,omitempty"`
	Seq             int64                `json:"seq"`
	ContentType     string               `json:"content_type"`
	Payload         string               `json:"payload"`
	Encryption      json.RawMessage      `json:"encryption"`
	KeyEnvelopes    []MessageKeyEnvelope `json:"key_envelopes"`
	Receipts        []MessageReceipt     `json:"receipts"`
	CreatedAt       time.Time            `json:"created_at"`
}

type MessageReceipt struct {
	MessageID   string     `json:"message_id"`
	UserID      string     `json:"user_id"`
	Status      string     `json:"status"`
	DeliveredAt *time.Time `json:"delivered_at,omitempty"`
	ReadAt      *time.Time `json:"read_at,omitempty"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

type MessageKeyEnvelope struct {
	MessageID    string `json:"message_id"`
	UserID       string `json:"user_id"`
	EncryptedKey string `json:"encrypted_key"`
	Algorithm    string `json:"algorithm"`
}

const (
	MessageStatusSent      = "sent"
	MessageStatusDelivered = "delivered"
	MessageStatusRead      = "read"
)

func DirectChatKey(firstUserID, secondUserID string) string {
	if firstUserID < secondUserID {
		return firstUserID + ":" + secondUserID
	}
	return secondUserID + ":" + firstUserID
}
