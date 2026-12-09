package domain

import (
	"encoding/json"
	"time"
)

type UserStatus string

const (
	UserStatusActive  UserStatus = "active"
	UserStatusBlocked UserStatus = "blocked"
	UserStatusDeleted UserStatus = "deleted"
)

type UserRole string

const (
	UserRoleUser    UserRole = "user"
	UserRoleAdmin   UserRole = "admin"
	UserRoleAuditor UserRole = "auditor"
)

type User struct {
	ID                   string     `json:"id"`
	Username             string     `json:"username"`
	UsernameNormalized   string     `json:"-"`
	Status               UserStatus `json:"status"`
	Role                 UserRole   `json:"role"`
	ConsentPolicyVersion string     `json:"consent_policy_version,omitempty"`
	ConsentAt            time.Time  `json:"consent_at,omitempty"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"-"`
}

type AuthUser struct {
	User
	PasswordHash string
}

type Device struct {
	ID             string     `json:"id"`
	UserID         string     `json:"user_id"`
	Name           string     `json:"name"`
	PublicKey      string     `json:"public_key"`
	KeyAlgorithm   string     `json:"key_algorithm"`
	KeyFingerprint string     `json:"key_fingerprint"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"-"`
	LastSeenAt     *time.Time `json:"last_seen_at,omitempty"`
	RevokedAt      *time.Time `json:"revoked_at,omitempty"`
}

type AuthSession struct {
	ID                string     `json:"id"`
	UserID            string     `json:"user_id"`
	DeviceID          string     `json:"device_id"`
	CreatedAt         time.Time  `json:"created_at"`
	LastSeenAt        time.Time  `json:"last_seen_at"`
	IdleExpiresAt     time.Time  `json:"idle_expires_at"`
	AbsoluteExpiresAt time.Time  `json:"absolute_expires_at"`
	RevokedAt         *time.Time `json:"revoked_at,omitempty"`
	RevokeReason      *string    `json:"revoke_reason,omitempty"`
	IP                string     `json:"ip,omitempty"`
	UserAgent         string     `json:"user_agent,omitempty"`
}

type RefreshToken struct {
	ID                string
	SessionID         string
	TokenHash         string
	CreatedAt         time.Time
	ExpiresAt         time.Time
	UsedAt            *time.Time
	ReplacedByTokenID *string
	RevokedAt         *time.Time
}

type AuthToken struct {
	Token     string
	TokenType string
	ExpiresAt time.Time
}

type AccessTokenClaims struct {
	UserID    string
	DeviceID  string
	SessionID string
	TokenID   string
	IssuedAt  time.Time
	ExpiresAt time.Time
}

type AuthContext struct {
	User                 User
	Device               Device
	Session              AuthSession
	AccessTokenExpiresAt time.Time
}

type SecurityContext struct {
	IP        string
	UserAgent string
	RequestID string
}

type ChatType string

const (
	ChatTypeDirect ChatType = "direct"
	ChatTypeGroup  ChatType = "group"
)

type ChatMemberRole string

const (
	ChatMemberRoleOwner  ChatMemberRole = "owner"
	ChatMemberRoleAdmin  ChatMemberRole = "admin"
	ChatMemberRoleMember ChatMemberRole = "member"
)

type Chat struct {
	ID        string    `json:"id"`
	Type      ChatType  `json:"type"`
	Title     *string   `json:"title,omitempty"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

type ChatMember struct {
	ChatID         string         `json:"chat_id"`
	UserID         string         `json:"user_id"`
	Role           ChatMemberRole `json:"role"`
	JoinedAt       time.Time      `json:"joined_at"`
	LeftAt         *time.Time     `json:"left_at,omitempty"`
	VisibleFromSeq int64          `json:"visible_from_seq"`
	LastReadSeq    int64          `json:"last_read_seq"`
}

type Message struct {
	ID             string          `json:"id"`
	ChatID         string          `json:"chat_id"`
	SenderID       string          `json:"sender_id"`
	SenderDeviceID string          `json:"sender_device_id"`
	ClientMsgID    string          `json:"client_msg_id"`
	ChatSeq        int64           `json:"chat_seq"`
	Type           string          `json:"type"`
	Ciphertext     string          `json:"ciphertext"`
	IV             string          `json:"iv"`
	Mentions       json.RawMessage `json:"mentions"`
	CreatedAt      time.Time       `json:"created_at"`
}

type MessageKey struct {
	MessageID  string    `json:"message_id"`
	DeviceID   string    `json:"device_id"`
	UserID     string    `json:"user_id"`
	WrappedKey string    `json:"wrapped_key"`
	Algorithm  string    `json:"algorithm"`
	CreatedAt  time.Time `json:"created_at"`
}

type MessageStatus string

const (
	MessageStatusSent      MessageStatus = "sent"
	MessageStatusDelivered MessageStatus = "delivered"
	MessageStatusRead      MessageStatus = "read"
)

type MessageReceipt struct {
	MessageID   string        `json:"message_id"`
	UserID      string        `json:"user_id"`
	Status      MessageStatus `json:"status"`
	DeliveredAt *time.Time    `json:"delivered_at,omitempty"`
	ReadAt      *time.Time    `json:"read_at,omitempty"`
	UpdatedAt   time.Time     `json:"updated_at"`
}

type DeviceEvent struct {
	DeviceID  string          `json:"device_id"`
	SyncSeq   int64           `json:"sync_seq"`
	EventType string          `json:"event_type"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"created_at"`
}

type AuditEvent struct {
	Sequence      int64
	OccurredAt    time.Time
	ActorUserID   *string
	ActorDeviceID *string
	EventType     string
	ObjectType    string
	ObjectID      string
	Result        string
	SourceIP      string
	UserAgent     string
	RequestID     string
	Metadata      map[string]any
	PreviousHash  string
	EntryHash     string
}

func DirectChatKey(firstUserID, secondUserID string) string {
	if firstUserID < secondUserID {
		return firstUserID + ":" + secondUserID
	}
	return secondUserID + ":" + firstUserID
}

type CreateDirectChatInput struct {
	ID         string
	DirectKey  string
	CreatedBy  string
	FirstUser  string
	SecondUser string
	CreatedAt  time.Time
}

type ChatWithMembers struct {
	Chat    Chat
	Members []ChatMember
}

type MessageKeyInput struct {
	DeviceID   string
	WrappedKey string
	Algorithm  string
}

type NewDeviceEventRecord struct {
	DeviceID  string
	EventType string
	Payload   json.RawMessage
}

type MessageEventFactory func(stored StoredMessage) []NewDeviceEventRecord

type NewMessageRecord struct {
	ID             string
	ChatID         string
	SenderID       string
	SenderDeviceID string
	ClientMsgID    string
	Type           string
	Ciphertext     string
	IV             string
	Mentions       json.RawMessage
	CreatedAt      time.Time
	Keys           []MessageKeyInput
	ParticipantIDs []string
}

type StoredMessage struct {
	Message Message
	Keys    []MessageKey
}

type MessageHistoryFilter struct {
	ChatID       string
	UserID       string
	DeviceID     string
	AfterSeq     int64
	Limit        int
	SenderID     string
	Type         string
	CreatedFrom  *time.Time
	CreatedUntil *time.Time
}

type DeviceMessage struct {
	Message Message
	Key     *MessageKey
	Status  *MessageReceipt
}

type MessageReceiptInput struct {
	MessageID string
	UserID    string
	Status    MessageStatus
	At        time.Time
}

type RealtimeEvent struct {
	Type    string `json:"type"`
	Payload any    `json:"payload,omitempty"`
}

type RealtimePublisher interface {
	PublishToDevice(deviceID string, event RealtimeEvent)
	DisconnectDevice(deviceID string, reason string)
	DisconnectUser(userID string, reason string)
}

type CreateGroupChatInput struct {
	ID        string
	Title     string
	CreatedBy string
	MemberIDs []string
	CreatedAt time.Time
}

type SyncEvent struct {
	DeviceID  string          `json:"device_id"`
	SyncSeq   int64           `json:"sync_seq"`
	EventType string          `json:"event_type"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"created_at"`
}

type RetentionConfig struct {
	MessageTTL      time.Duration
	DeviceEventTTL  time.Duration
	SessionGraceTTL time.Duration
}

type AuditLogEntry struct {
	Sequence   int64           `json:"sequence"`
	OccurredAt time.Time       `json:"occurred_at"`
	EventType  string          `json:"event_type"`
	ObjectType string          `json:"object_type,omitempty"`
	ObjectID   string          `json:"object_id,omitempty"`
	Result     string          `json:"result"`
	RequestID  string          `json:"request_id,omitempty"`
	Metadata   json.RawMessage `json:"metadata"`
	EntryHash  string          `json:"entry_hash"`
}

type AdminUser struct {
	User
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}

type AuditFilter struct {
	ActorUserID string
	EventType   string
	ObjectType  string
	ObjectID    string
	RequestID   string
	From        *time.Time
	Until       *time.Time
	BeforeSeq   int64
	Limit       int
}
