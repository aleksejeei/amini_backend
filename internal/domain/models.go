package domain

import (
	"crypto/sha256"
	"encoding/hex"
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
	ID                   string
	Username             string
	UsernameNormalized   string
	Status               UserStatus
	Role                 UserRole
	ConsentPolicyVersion string
	ConsentAt            time.Time
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

type UserWithPresence struct {
	User
	Online bool
}

type AuthUser struct {
	User
	PasswordHash string
}

type Device struct {
	ID           string
	UserID       string
	Name         string
	PublicKey    string
	KeyAlgorithm string
	Fingerprint  string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	LastSeenAt   *time.Time
	RevokedAt    *time.Time
}

func (d Device) Active() bool {
	return d.RevokedAt == nil
}

func (d Device) HasKey() bool {
	return d.PublicKey != "" && d.Fingerprint != ""
}

type AuthSession struct {
	ID                string
	UserID            string
	DeviceID          string
	CreatedAt         time.Time
	LastSeenAt        time.Time
	AbsoluteExpiresAt time.Time
	RevokedAt         *time.Time
	RevokeReason      *string
	IP                string
	UserAgent         string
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
	ID        string
	Type      ChatType
	Title     *string
	CreatedBy string
	CreatedAt time.Time
}

type ChatMember struct {
	ChatID             string
	UserID             string
	Role               ChatMemberRole
	JoinedAt           time.Time
	LeftAt             *time.Time
	VisibleFromSeq     int64
	LastReadSeq        int64
	NotificationsMuted bool
}

type ChatSummary struct {
	Chat               Chat
	UnreadCount        int
	NotificationsMuted bool
}

type Message struct {
	ID             string
	ChatID         string
	SenderID       string
	SenderDeviceID string
	ClientMsgID    string
	Seq            int64
	Type           string
	Data           string
	IV             string
	Mentions       json.RawMessage
	CreatedAt      time.Time
}

type MessageKey struct {
	MessageID string
	DeviceID  string
	UserID    string
	Key       string
	Algorithm string
	CreatedAt time.Time
}

type MessageStatus string

const (
	MessageStatusSent      MessageStatus = "sent"
	MessageStatusDelivered MessageStatus = "delivered"
	MessageStatusRead      MessageStatus = "read"
)

type MessageReceipt struct {
	MessageID   string
	UserID      string
	Status      MessageStatus
	DeliveredAt *time.Time
	ReadAt      *time.Time
	UpdatedAt   time.Time
}

type DeviceEvent struct {
	DeviceID  string
	Seq       int64
	EventType string
	Payload   json.RawMessage
	CreatedAt time.Time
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

func DirectChatID(firstUserID, secondUserID string) string {
	if secondUserID < firstUserID {
		firstUserID, secondUserID = secondUserID, firstUserID
	}
	sum := sha256.Sum256([]byte(firstUserID + ":" + secondUserID))
	return hex.EncodeToString(sum[:])
}

type CreateDirectChatInput struct {
	ID         string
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
	DeviceID string
	Key      string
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
	Data           string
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
	ChatID          string
	UserID          string
	DeviceID        string
	BeforeCreatedAt *time.Time
	BeforeID        string
	Limit           int
	SenderID        string
	Type            string
	CreatedFrom     *time.Time
	CreatedUntil    *time.Time
}

type DeviceMessage struct {
	Message Message
	Key     *MessageKey
	Status  MessageStatus
}

type MessageReceiptInput struct {
	MessageID string
	UserID    string
	Status    MessageStatus
	At        time.Time
}

type RealtimeEvent struct {
	Type    string
	ID      string
	Payload any
}

type RealtimePublisher interface {
	PublishToDevice(deviceID string, event RealtimeEvent)
	DisconnectDevice(deviceID string, reason string)
	DisconnectUser(userID string, reason string)
}

type PresenceProvider interface {
	OnlineUsers() []string
}

type CreateGroupChatInput struct {
	ID        string
	Title     string
	CreatedBy string
	MemberIDs []string
	CreatedAt time.Time
}

type SyncEvent struct {
	DeviceID  string
	Seq       int64
	EventType string
	Payload   json.RawMessage
	CreatedAt time.Time
}

type File struct {
	ID          string
	OwnerID     string
	ChatID      string
	Size        int64
	StoragePath string
	CreatedAt   time.Time
}

type PushSubscription struct {
	ID        string
	UserID    string
	DeviceID  string
	Endpoint  string
	P256DH    string
	Auth      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type KeyBackup struct {
	DeviceID  string
	UserID    string
	Blob      []byte
	CreatedAt time.Time
	UpdatedAt time.Time
}

type RetentionConfig struct {
	MessageTTL      time.Duration
	DeviceEventTTL  time.Duration
	SessionGraceTTL time.Duration
	FileTTL         time.Duration
}

type AuditLogEntry struct {
	Sequence   int64
	OccurredAt time.Time
	EventType  string
	ObjectType string
	ObjectID   string
	Result     string
	RequestID  string
	Metadata   json.RawMessage
	EntryHash  string
}

type AdminUser struct {
	User
	DeletedAt *time.Time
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
