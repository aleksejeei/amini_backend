package postgresstore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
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
		VALUES($1::uuid,$2,$3,'hash','active','user','test',now())
	`, id, username, strings.ToLower(username))
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	return id
}

func createIntegrationDevice(t *testing.T, pool *pgxpool.Pool, userID, name string) string {
	t.Helper()
	id := uuid.NewString()
	_, err := pool.Exec(context.Background(), `
		INSERT INTO devices(id,user_id,name,pubkey,fingerprint,last_seen_at)
		VALUES($1::uuid,$2::uuid,$3,'integration-spki','0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef',now())
	`, id, userID, name)
	if err != nil {
		t.Fatalf("create device: %v", err)
	}
	return id
}

func deterministicDirectID(first, second string) string {
	ids := []string{first, second}
	sort.Strings(ids)
	sum := sha256.Sum256([]byte(ids[0] + ":" + ids[1]))
	return hex.EncodeToString(sum[:])
}

func TestSaveEncryptedMessageUsesGlobalSequenceAndIdempotency(t *testing.T) {
	store, pool := integrationStore(t)
	ctx := context.Background()
	firstUser := createIntegrationUser(t, pool, "alice")
	secondUser := createIntegrationUser(t, pool, "bob")
	firstDevice := createIntegrationDevice(t, pool, firstUser, "alice phone")
	secondDevice := createIntegrationDevice(t, pool, secondUser, "bob laptop")

	chat, err := store.CreateDirectChat(ctx, domain.CreateDirectChatInput{
		ID: deterministicDirectID(firstUser, secondUser), CreatedBy: firstUser,
		FirstUser: firstUser, SecondUser: secondUser, CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("create direct chat: %v", err)
	}

	record := domain.NewMessageRecord{
		ID: uuid.NewString(), ChatID: chat.Chat.ID, SenderID: firstUser, SenderDeviceID: firstDevice,
		ClientMsgID: uuid.NewString(), Type: "text", Data: "ZW5jcnlwdGVk", IV: "MTIzNDU2Nzg5MDEy",
		Mentions: json.RawMessage(`[]`), CreatedAt: time.Now().UTC(),
		Keys:           []domain.MessageKeyInput{{DeviceID: firstDevice, Key: "sender-key"}, {DeviceID: secondDevice, Key: "recipient-key"}},
		ParticipantIDs: []string{firstUser, secondUser},
	}
	stored, duplicate, err := store.SaveEncryptedMessage(ctx, record, func(stored domain.StoredMessage) []domain.NewDeviceEventRecord {
		return []domain.NewDeviceEventRecord{{DeviceID: secondDevice, EventType: "message", Payload: json.RawMessage(`{"ok":true}`)}}
	})
	if err != nil {
		t.Fatalf("save encrypted message: %v", err)
	}
	if duplicate || stored.Message.Seq <= 0 {
		t.Fatalf("expected new globally sequenced message: duplicate=%v seq=%d", duplicate, stored.Message.Seq)
	}

	again, duplicate, err := store.SaveEncryptedMessage(ctx, record)
	if err != nil || !duplicate || again.Message.ID != stored.Message.ID || again.Message.Seq != stored.Message.Seq {
		t.Fatalf("idempotent replay mismatch: duplicate=%v err=%v", duplicate, err)
	}
	record.Data = "different"
	if _, _, err := store.SaveEncryptedMessage(ctx, record); err != domain.ErrConflict {
		t.Fatalf("conflicting client_msg_id must return ErrConflict, got %v", err)
	}

	missingKey := record
	missingKey.ID = uuid.NewString()
	missingKey.ClientMsgID = uuid.NewString()
	missingKey.Data = "ZW5jcnlwdGVk"
	missingKey.Keys = missingKey.Keys[:1]
	if _, _, err := store.SaveEncryptedMessage(ctx, missingKey); err != domain.ErrKeyMismatch {
		t.Fatalf("incomplete exact key fan-out must return ErrKeyMismatch, got %v", err)
	}

	staleMembers := record
	staleMembers.ID = uuid.NewString()
	staleMembers.ClientMsgID = uuid.NewString()
	staleMembers.Data = "ZW5jcnlwdGVk"
	staleMembers.ParticipantIDs = staleMembers.ParticipantIDs[:1]
	if _, _, err := store.SaveEncryptedMessage(ctx, staleMembers); err != domain.ErrConflict {
		t.Fatalf("stale member fan-out must return ErrConflict, got %v", err)
	}

	var rejectedCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM messages WHERE id = ANY($1::uuid[])`, []string{missingKey.ID, staleMembers.ID}).Scan(&rejectedCount); err != nil {
		t.Fatalf("count rejected messages: %v", err)
	}
	if rejectedCount != 0 {
		t.Fatalf("invalid fan-out messages must not be persisted, got %d", rejectedCount)
	}

	var eventCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM device_events WHERE device_id=$1::uuid AND event_type='message'`, secondDevice).Scan(&eventCount); err != nil {
		t.Fatalf("count transactional events: %v", err)
	}
	if eventCount != 1 {
		t.Fatalf("expected one transactional outbox event, got %d", eventCount)
	}
}
