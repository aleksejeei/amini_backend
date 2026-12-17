package postgresstore

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"amini/internal/domain"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type historyFixture struct {
	chatID         string
	firstUserID    string
	secondUserID   string
	firstDeviceID  string
	secondDeviceID string
}

func createHistoryFixture(t *testing.T, store *Store, pool *pgxpool.Pool) historyFixture {
	t.Helper()
	firstUser := createIntegrationUser(t, pool, "alice")
	secondUser := createIntegrationUser(t, pool, "bob")
	firstDevice := createIntegrationDevice(t, pool, firstUser, "alice phone")
	secondDevice := createIntegrationDevice(t, pool, secondUser, "bob laptop")
	chat, err := store.CreateDirectChat(context.Background(), domain.CreateDirectChatInput{
		ID: deterministicDirectID(firstUser, secondUser), CreatedBy: firstUser,
		FirstUser: firstUser, SecondUser: secondUser, CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("create direct chat: %v", err)
	}
	return historyFixture{chatID: chat.Chat.ID, firstUserID: firstUser, secondUserID: secondUser, firstDeviceID: firstDevice, secondDeviceID: secondDevice}
}

func (fixture historyFixture) saveMessageAt(t *testing.T, store *Store, createdAt time.Time) domain.StoredMessage {
	t.Helper()
	record := domain.NewMessageRecord{
		ID: uuid.NewString(), ChatID: fixture.chatID, SenderID: fixture.firstUserID, SenderDeviceID: fixture.firstDeviceID,
		ClientMsgID: uuid.NewString(), Type: "text", Data: "ZW5jcnlwdGVk", IV: "MTIzNDU2Nzg5MDEy",
		Mentions: json.RawMessage(`[]`), CreatedAt: createdAt,
		Keys:           []domain.MessageKeyInput{{DeviceID: fixture.firstDeviceID, Key: "sender-key"}, {DeviceID: fixture.secondDeviceID, Key: "recipient-key"}},
		ParticipantIDs: []string{fixture.firstUserID, fixture.secondUserID},
	}
	stored, duplicate, err := store.SaveEncryptedMessage(context.Background(), record)
	if err != nil {
		t.Fatalf("save message at %v: %v", createdAt, err)
	}
	if duplicate {
		t.Fatalf("message at %v unexpectedly duplicate", createdAt)
	}
	return stored
}

func (fixture historyFixture) historyFilter() domain.MessageHistoryFilter {
	return domain.MessageHistoryFilter{ChatID: fixture.chatID, UserID: fixture.firstUserID, DeviceID: fixture.firstDeviceID, Limit: 10}
}

func TestHistoryPaginationDoesNotSkipSameMillisecondMessages(t *testing.T) {
	store, pool := integrationStore(t)
	ctx := context.Background()
	fixture := createHistoryFixture(t, store, pool)

	base := time.UnixMilli(1735689600466).UTC()
	older := fixture.saveMessageAt(t, store, base.Add(100*time.Microsecond))
	newer := fixture.saveMessageAt(t, store, base.Add(700*time.Microsecond))

	filter := fixture.historyFilter()
	filter.Limit = 1
	firstPage, err := store.ListMessages(ctx, filter)
	if err != nil {
		t.Fatalf("list first page: %v", err)
	}
	if len(firstPage) != 1 || firstPage[0].Message.ID != newer.Message.ID {
		t.Fatalf("first page must contain only the newer message, got %d items", len(firstPage))
	}

	boundary := firstPage[0].Message.CreatedAt
	filter.BeforeCreatedAt = &boundary
	filter.BeforeID = firstPage[0].Message.ID
	secondPage, err := store.ListMessages(ctx, filter)
	if err != nil {
		t.Fatalf("list second page: %v", err)
	}
	if len(secondPage) != 1 || secondPage[0].Message.ID != older.Message.ID {
		t.Fatalf("second page must contain only the older same-millisecond message, got %d items", len(secondPage))
	}

	olderBoundary := secondPage[0].Message.CreatedAt
	filter.BeforeCreatedAt = &olderBoundary
	filter.BeforeID = secondPage[0].Message.ID
	thirdPage, err := store.ListMessages(ctx, filter)
	if err != nil {
		t.Fatalf("list third page: %v", err)
	}
	if len(thirdPage) != 0 {
		t.Fatalf("third page must be empty, got %d items", len(thirdPage))
	}
}

func TestHistoryUntilExclusiveUpperBound(t *testing.T) {
	store, pool := integrationStore(t)
	ctx := context.Background()
	fixture := createHistoryFixture(t, store, pool)

	const boundaryMillis = 1735689600402
	inside := time.UnixMilli(boundaryMillis).UTC().Add(440 * time.Microsecond)
	outside := time.UnixMilli(boundaryMillis + 1).UTC()
	fixture.saveMessageAt(t, store, inside)
	fixture.saveMessageAt(t, store, outside)

	exclusiveBound := time.UnixMilli(boundaryMillis).UTC().Add(time.Millisecond)
	inclusiveStart := time.UnixMilli(boundaryMillis).UTC()
	filter := fixture.historyFilter()
	filter.CreatedFrom = &inclusiveStart
	filter.CreatedUntil = &exclusiveBound
	items, err := store.ListMessages(ctx, filter)
	if err != nil {
		t.Fatalf("list history: %v", err)
	}
	if len(items) != 1 || !items[0].Message.CreatedAt.Equal(inside) {
		t.Fatalf("inclusive until must keep only the message inside the boundary millisecond, got %d items", len(items))
	}
}
