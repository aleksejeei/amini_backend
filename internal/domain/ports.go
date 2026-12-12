package domain

import (
	"context"
	"encoding/json"
	"io"
	"time"
)

type CreateUserInput struct {
	ID                   string
	Username             string
	UsernameNormalized   string
	PasswordHash         string
	ConsentPolicyVersion string
	ConsentAt            time.Time
}

type NewDeviceRecord struct {
	ID         string
	UserID     string
	Name       string
	CreatedAt  time.Time
	LastSeenAt time.Time
}

type NewSessionRecord struct {
	ID                string
	UserID            string
	DeviceID          string
	CreatedAt         time.Time
	LastSeenAt        time.Time
	AbsoluteExpiresAt time.Time
	IP                string
	UserAgent         string
}

type NewRefreshTokenRecord struct {
	ID        string
	SessionID string
	TokenHash string
	CreatedAt time.Time
	ExpiresAt time.Time
}

type RotateRefreshTokenInput struct {
	PresentedTokenHash string
	NewToken           NewRefreshTokenRecord
	SessionLastSeenAt  time.Time
	Now                time.Time
}

type AuditEventInput struct {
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
}

type UserRepository interface {
	CreateUser(ctx context.Context, input CreateUserInput) (User, error)
	GetAuthUserByUsername(ctx context.Context, usernameNormalized string) (AuthUser, error)
	GetUserByID(ctx context.Context, userID string) (User, error)
	SearchUsers(ctx context.Context, usernamePrefixNormalized, cursorNormalized string, limit int) ([]User, error)
	UpdatePasswordAndRevokeSessions(ctx context.Context, userID, passwordHash, revokeReason string, revokedAt time.Time) error
}

type DeviceRepository interface {
	CreateSessionWithNewDevice(ctx context.Context, device NewDeviceRecord, session NewSessionRecord, refreshToken NewRefreshTokenRecord) (Device, AuthSession, error)
	CreateSessionWithExistingDevice(ctx context.Context, deviceID string, session NewSessionRecord, refreshToken NewRefreshTokenRecord) (Device, AuthSession, error)
	ListDevicesByUser(ctx context.Context, userID string) ([]Device, error)
	ListActiveDevicesByUser(ctx context.Context, userID string) ([]Device, error)
	RegisterDeviceKey(ctx context.Context, userID, deviceID, publicKey, fingerprint string) (Device, error)
	RenameDevice(ctx context.Context, userID, deviceID, name string) (Device, error)
	RevokeDeviceAndSessions(ctx context.Context, userID, deviceID, reason string, revokedAt time.Time) (Device, error)
}

type SessionRepository interface {
	GetAuthContext(ctx context.Context, sessionID string) (AuthContext, error)
	TouchSession(ctx context.Context, sessionID string, seenAt time.Time) error
	RotateRefreshToken(ctx context.Context, input RotateRefreshTokenInput) (AuthContext, error)
	RevokeSession(ctx context.Context, sessionID, reason string, revokedAt time.Time) error
	RevokeAllUserSessions(ctx context.Context, userID, reason string, revokedAt time.Time) error
}

type LoginAttemptRepository interface {
	FailedLoginWindow(ctx context.Context, usernameNormalized, ip string, since time.Time) (count int, oldestFailure time.Time, err error)
	RecordLoginAttempt(ctx context.Context, usernameNormalized, ip string, success bool) error
	ClearLoginAttempts(ctx context.Context, usernameNormalized, ip string) error
}

type AuditRepository interface {
	AppendAuditEvent(ctx context.Context, input AuditEventInput) error
}

type PasswordHasher interface {
	Hash(password string) (string, error)
	Compare(hash, password string) bool
}

type AccessTokenProvider interface {
	Issue(userID, sessionID, deviceID string) (AuthToken, error)
	Parse(token string) (AccessTokenClaims, error)
}

type ChatRepository interface {
	GroupChatRepository
	CreateDirectChat(ctx context.Context, input CreateDirectChatInput) (ChatWithMembers, error)
	GetDirectChatByID(ctx context.Context, chatID string) (ChatWithMembers, error)
	ListChatsByUser(ctx context.Context, userID string) ([]Chat, error)
	GetChatForUser(ctx context.Context, chatID, userID string) (ChatWithMembers, error)
	GetChatMember(ctx context.Context, chatID, userID string) (ChatMember, error)
	ListActiveMembers(ctx context.Context, chatID string) ([]ChatMember, error)
	SetChatNotificationsMuted(ctx context.Context, chatID, userID string, muted bool) error
}

type GroupChatRepository interface {
	CreateGroupChat(ctx context.Context, input CreateGroupChatInput) (ChatWithMembers, error)
	AddChatMember(ctx context.Context, chatID, userID, actorID string, role ChatMemberRole, at time.Time) error
	RemoveChatMember(ctx context.Context, chatID, userID string, at time.Time) error
	ChangeChatMemberRole(ctx context.Context, chatID, userID string, role ChatMemberRole) error
}

type MessageRepository interface {
	SaveEncryptedMessage(ctx context.Context, input NewMessageRecord, eventFactories ...MessageEventFactory) (StoredMessage, bool, error)
	ListMessages(ctx context.Context, filter MessageHistoryFilter) ([]DeviceMessage, error)
	GetDeviceMessage(ctx context.Context, messageID, userID, deviceID string) (DeviceMessage, error)
	MarkMessageDelivered(ctx context.Context, input MessageReceiptInput) (MessageReceipt, error)
	MarkChatRead(ctx context.Context, chatID, userID string, upToSeq int64, at time.Time) error
	CountUnreadMessages(ctx context.Context, userID string) (int, error)
	CountUnreadMessagesInChat(ctx context.Context, chatID, userID string) (int, error)
}

type SyncRepository interface {
	GetLastSyncSeq(ctx context.Context, deviceID string) (int64, error)
}

type SyncEventRepository interface {
	AppendDeviceEvent(ctx context.Context, deviceID, eventType string, payload json.RawMessage, at time.Time) (int64, error)
	ListDeviceEvents(ctx context.Context, deviceID string, sinceSeq int64, limit int) ([]SyncEvent, error)
}

type FileRepository interface {
	CreateFile(ctx context.Context, file File) error
	GetFileForUser(ctx context.Context, fileID, userID string) (File, error)
	ListExpiredFiles(ctx context.Context, before time.Time, limit int) ([]File, error)
	DeleteFile(ctx context.Context, fileID string) error
}

type FileStorage interface {
	Save(ctx context.Context, storagePath string, reader io.Reader) (int64, error)
	Open(ctx context.Context, storagePath string) (io.ReadCloser, error)
	Delete(ctx context.Context, storagePath string) error
}

type PushRepository interface {
	UpsertPushSubscription(ctx context.Context, subscription PushSubscription) (PushSubscription, error)
	ListPushSubscriptionsByUser(ctx context.Context, userID string) ([]PushSubscription, error)
	DeletePushSubscription(ctx context.Context, deviceID string) error
	DeletePushSubscriptionByEndpoint(ctx context.Context, endpoint string) error
}

type PushSender interface {
	Send(ctx context.Context, subscription PushSubscription, payload []byte) error
}

type KeyBackupRepository interface {
	ListRecoveryMessages(ctx context.Context, scope RecoveryScope, after int64, limit int) ([]RecoveryMessage, error)
	RestoreMessageKeys(ctx context.Context, scope RecoveryScope, keys []RestoredKey) error
	UpsertKeyBackup(ctx context.Context, backup KeyBackup) (KeyBackup, error)
	GetKeyBackup(ctx context.Context, userID, deviceID string) (KeyBackup, error)
	ListKeyBackupsByUser(ctx context.Context, userID string) ([]KeyBackup, error)
	DeleteKeyBackup(ctx context.Context, userID, deviceID string) error
}

type PrivacyRepository interface {
	ExportUserData(ctx context.Context, userID string) (map[string]any, error)
	DeleteUserNow(ctx context.Context, userID string, purgeAfter, at time.Time) error
}

type RetentionRepository interface {
	CleanupRetention(ctx context.Context, cfg RetentionConfig, now time.Time) error
}

type AdminRepository interface {
	ListUsersAdmin(ctx context.Context, limit int) ([]AdminUser, error)
	SetUserStatus(ctx context.Context, userID string, status UserStatus, at time.Time) error
	PromoteBootstrapAdmin(ctx context.Context, username string) (bool, error)
	ListAuditEvents(ctx context.Context, filter AuditFilter) ([]AuditLogEntry, error)
	VerifyAuditChain(ctx context.Context) (bool, int64, error)
}
