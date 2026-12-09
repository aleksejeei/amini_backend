package postgresstore

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"amini/internal/domain"
	"amini/internal/infrastructure/postgres"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func integrationStore(t *testing.T) (*Store, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("AMINI_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("AMINI_TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse test database URL: %v", err)
	}
	if !strings.Contains(strings.ToLower(config.ConnConfig.Database), "test") {
		t.Fatalf("refusing integration test outside a database whose name contains 'test': %q", config.ConnConfig.Database)
	}
	random := make([]byte, 6)
	if _, err := rand.Read(random); err != nil {
		t.Fatalf("generate schema suffix: %v", err)
	}
	schema := "integration_" + hex.EncodeToString(random)
	if config.ConnConfig.RuntimeParams == nil {
		config.ConnConfig.RuntimeParams = make(map[string]string)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	ctx := context.Background()
	if _, err := pool.Exec(ctx, fmt.Sprintf("CREATE SCHEMA %s", schema)); err != nil {
		pool.Close()
		t.Fatalf("create integration schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", schema))
		pool.Close()
	})
	if err := postgres.Migrate(ctx, pool); err != nil {
		pool.Close()
		t.Fatalf("run migrations: %v", err)
	}
	return New(pool), pool
}

func createIntegrationUser(t *testing.T, pool *pgxpool.Pool, username string) string {
	t.Helper()
	id := uuid.NewString()
	_, err := pool.Exec(context.Background(), `
		INSERT INTO users(id,username,username_normalized,password_hash,status,role,consent_policy_version,consent_at)
		VALUES($1,$2,$3,'hash','active','user','test',now())
	`, id, username, strings.ToLower(username))
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	return id
}

func createIntegrationDevice(t *testing.T, pool *pgxpool.Pool, userID string) string {
	t.Helper()
	id := uuid.NewString()
	_, err := pool.Exec(context.Background(), `
		INSERT INTO devices(id,user_id,name,public_key,key_algorithm,key_fingerprint)
		VALUES($1,$2,'integration','key','RSA-OAEP-SHA-256','fingerprint')
	`, id, userID)
	if err != nil {
		t.Fatalf("create device: %v", err)
	}
	return id
}

func integrationMessageInput(chatID, senderID, senderDeviceID string, keys []string, participants []string) domain.NewMessageRecord {
	messageKeys := make([]domain.MessageKeyInput, 0, len(keys))
	for _, deviceID := range keys {
		messageKeys = append(messageKeys, domain.MessageKeyInput{
			DeviceID: deviceID, WrappedKey: base64.StdEncoding.EncodeToString(make([]byte, 256)), Algorithm: "RSA-OAEP-SHA-256",
		})
	}
	mentions, _ := json.Marshal([]string{senderID, uuid.NewString()})
	return domain.NewMessageRecord{
		ID: uuid.NewString(), ChatID: chatID, SenderID: senderID, SenderDeviceID: senderDeviceID,
		ClientMsgID: uuid.NewString(), Type: "text",
		Ciphertext: base64.StdEncoding.EncodeToString([]byte("0123456789abcdef")),
		IV:         base64.StdEncoding.EncodeToString([]byte("123456789012")), Mentions: mentions,
		CreatedAt: time.Now().UTC(), Keys: messageKeys, ParticipantIDs: participants,
	}
}

func TestPostgreSQLIntegrationGroupVisibilityAndIdempotency(t *testing.T) {
	store, pool := integrationStore(t)
	ctx := context.Background()
	owner := createIntegrationUser(t, pool, "owner")
	member := createIntegrationUser(t, pool, "member")
	joiner := createIntegrationUser(t, pool, "joiner")
	ownerDevice := createIntegrationDevice(t, pool, owner)
	memberDevice := createIntegrationDevice(t, pool, member)
	joinerDevice := createIntegrationDevice(t, pool, joiner)

	chat, err := store.CreateGroupChat(ctx, domain.CreateGroupChatInput{ID: uuid.NewString(), Title: "integration", CreatedBy: owner, MemberIDs: []string{member}, CreatedAt: time.Now().UTC()})
	if err != nil {
		t.Fatalf("create group chat: %v", err)
	}
	participants := []string{owner, member}
	firstInput := integrationMessageInput(chat.Chat.ID, owner, ownerDevice, []string{ownerDevice, memberDevice}, participants)
	first, duplicate, err := store.SaveEncryptedMessage(ctx, firstInput, func(stored domain.StoredMessage) []domain.NewDeviceEventRecord {
		payload, _ := json.Marshal(map[string]any{"message_id": stored.Message.ID, "chat_seq": stored.Message.ChatSeq})
		return []domain.NewDeviceEventRecord{{DeviceID: memberDevice, EventType: "message", Payload: payload}}
	})
	if err != nil {
		t.Fatalf("save first message: %v", err)
	}
	if duplicate {
		t.Fatal("first save unexpectedly marked duplicate")
	}
	if _, duplicate, err = store.SaveEncryptedMessage(ctx, firstInput); err != nil || !duplicate {
		t.Fatalf("same idempotency key/content should return duplicate without error: duplicate=%v err=%v", duplicate, err)
	}

	concurrentInput := integrationMessageInput(chat.Chat.ID, owner, ownerDevice, []string{ownerDevice, memberDevice}, participants)
	var wait sync.WaitGroup
	results := make(chan bool, 2)
	errorsChannel := make(chan error, 2)
	for index := 0; index < 2; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, duplicate, err := store.SaveEncryptedMessage(ctx, concurrentInput)
			if err != nil {
				errorsChannel <- err
				return
			}
			results <- duplicate
		}()
	}
	wait.Wait()
	close(results)
	close(errorsChannel)
	for err := range errorsChannel {
		t.Fatalf("concurrent idempotent save failed: %v", err)
	}
	duplicateCount := 0
	responseCount := 0
	for duplicate := range results {
		responseCount++
		if duplicate {
			duplicateCount++
		}
	}
	if responseCount != 2 || duplicateCount != 1 {
		t.Fatalf("concurrent identical saves should produce two responses with exactly one duplicate, responses=%d duplicates=%d", responseCount, duplicateCount)
	}

	conflicting := firstInput
	conflicting.Ciphertext = base64.StdEncoding.EncodeToString([]byte("different-ciphertext"))
	if _, _, err = store.SaveEncryptedMessage(ctx, conflicting); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("conflicting idempotency key should return conflict, got %v", err)
	}
	var eventCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM device_events WHERE device_id=$1 AND event_type='message'`, memberDevice).Scan(&eventCount); err != nil {
		t.Fatalf("count transactional message events: %v", err)
	}
	if eventCount != 1 {
		t.Fatalf("transactional message event should be stored exactly once, got %d", eventCount)
	}

	if err := store.AddChatMember(ctx, chat.Chat.ID, joiner, owner, domain.ChatMemberRoleMember, time.Now().UTC()); err != nil {
		t.Fatalf("add joiner: %v", err)
	}
	participants = append(participants, joiner)
	secondInput := integrationMessageInput(chat.Chat.ID, owner, ownerDevice, []string{ownerDevice, memberDevice, joinerDevice}, participants)
	second, _, err := store.SaveEncryptedMessage(ctx, secondInput)
	if err != nil {
		t.Fatalf("save second message: %v", err)
	}

	joinerHistory, err := store.ListMessages(ctx, domain.MessageHistoryFilter{ChatID: chat.Chat.ID, UserID: joiner, DeviceID: joinerDevice, Limit: 10})
	if err != nil {
		t.Fatalf("list joiner history: %v", err)
	}
	if len(joinerHistory) != 1 || joinerHistory[0].Message.ID != second.Message.ID {
		t.Fatalf("joiner must see only messages after visible_from_seq; got %#v first=%d second=%d", joinerHistory, first.Message.ChatSeq, second.Message.ChatSeq)
	}
	if joinerHistory[0].Key == nil {
		t.Fatal("joiner history does not contain device-specific key envelope")
	}

	memberHistory, err := store.ListMessages(ctx, domain.MessageHistoryFilter{ChatID: chat.Chat.ID, UserID: member, DeviceID: memberDevice, Limit: 10})
	if err != nil {
		t.Fatalf("list member history: %v", err)
	}
	if len(memberHistory) != 2 {
		t.Fatalf("existing member should see both messages, got %d", len(memberHistory))
	}

	if err := store.RemoveChatMember(ctx, chat.Chat.ID, member, time.Now().UTC()); err != nil {
		t.Fatalf("remove member: %v", err)
	}
	if _, err := store.GetChatForUser(ctx, chat.Chat.ID, member); !errors.Is(err, domain.ErrNotChatMember) {
		t.Fatalf("removed member should lose membership authorization, got %v", err)
	}
}

func TestPostgreSQLIntegrationAuditChainAndAppendOnly(t *testing.T) {
	store, pool := integrationStore(t)
	ctx := context.Background()
	input := domain.AuditEventInput{
		EventType: "integration.test", ObjectType: "integration", ObjectID: "object", Result: "success",
		SourceIP: "127.0.0.1", UserAgent: "integration", RequestID: "integration-request", Metadata: map[string]any{"safe": true},
	}
	if err := store.AppendAuditEvent(ctx, input); err != nil {
		t.Fatalf("append audit event: %v", err)
	}
	valid, sequence, err := store.VerifyAuditChain(ctx)
	if err != nil {
		t.Fatalf("verify audit chain: %v", err)
	}
	if !valid || sequence != 1 {
		t.Fatalf("expected valid audit chain at sequence 1, valid=%v sequence=%d", valid, sequence)
	}
	if _, err := pool.Exec(ctx, `UPDATE audit_log SET event_type='tampered' WHERE entry_sequence=1`); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("audit_log update must be rejected by append-only trigger, got %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM audit_log WHERE entry_sequence=1`); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("audit_log delete must be rejected by append-only trigger, got %v", err)
	}
}

func TestPostgreSQLIntegrationNoPlaintextColumns(t *testing.T) {
	_, pool := integrationStore(t)
	var count int
	if err := pool.QueryRow(context.Background(), `
		SELECT count(*) FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'messages'
		  AND column_name IN ('plaintext','payload','content','text')
	`).Scan(&count); err != nil {
		t.Fatalf("inspect message columns: %v", err)
	}
	if count != 0 {
		t.Fatalf("messages table contains plaintext-like columns: %d", count)
	}
}
