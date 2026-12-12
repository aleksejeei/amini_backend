package postgresstore

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"amini/internal/domain"

	"github.com/google/uuid"
)

func TestHistoryRecovery(t *testing.T) {
	store, pool := integrationStore(t)
	ctx := context.Background()
	a := createIntegrationUser(t, pool, "alice")
	b := createIntegrationUser(t, pool, "bob")
	src := createIntegrationDevice(t, pool, a, "old")
	peer := createIntegrationDevice(t, pool, b, "peer")
	chatID := deterministicDirectID(a, b)
	_, err := store.CreateDirectChat(ctx, domain.CreateDirectChatInput{
		ID: chatID, CreatedBy: a, FirstUser: a, SecondUser: b, CreatedAt: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	send := func() domain.NewMessageRecord {
		record := domain.NewMessageRecord{
			ID: uuid.NewString(), ChatID: chatID, SenderID: b, SenderDeviceID: peer,
			ClientMsgID: uuid.NewString(), Type: "text", Data: "data", IV: "iv", Mentions: []byte("[]"), CreatedAt: time.Now(),
			Keys:           []domain.MessageKeyInput{{DeviceID: src, Key: "source"}, {DeviceID: peer, Key: "peer"}},
			ParticipantIDs: []string{a, b},
		}
		if _, _, err := store.SaveEncryptedMessage(ctx, record); err != nil {
			t.Fatal(err)
		}
		return record
	}
	first, second := send(), send()
	dst := createIntegrationDevice(t, pool, a, "new")
	scope := domain.RecoveryScope{UserID: a, SourceDeviceID: src, TargetDeviceID: dst, TargetFingerprint: strings.Repeat("0123456789abcdef", 4)}
	if _, err := store.ListRecoveryMessages(ctx, scope, 0, 10); !errors.Is(err, domain.ErrKeyBackupNotFound) {
		t.Fatalf("missing backup: %v", err)
	}
	for id, owner := range map[string]string{src: a, peer: b} {
		if _, err := store.UpsertKeyBackup(ctx, domain.KeyBackup{DeviceID: id, UserID: owner, Blob: []byte("blob"), CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	foreign := scope
	foreign.SourceDeviceID = peer
	if _, err := store.ListRecoveryMessages(ctx, foreign, 0, 10); !errors.Is(err, domain.ErrKeyBackupNotFound) {
		t.Fatalf("foreign backup: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE devices SET revoked_at=now() WHERE id=$1`, src); err != nil {
		t.Fatal(err)
	}
	page, err := store.ListRecoveryMessages(ctx, scope, 0, 1)
	if err != nil || len(page) != 1 || page[0].MessageID != first.ID || page[0].Key != "source" {
		t.Fatalf("first page: %v, size %d", err, len(page))
	}
	next, err := store.ListRecoveryMessages(ctx, scope, page[0].Seq, 1)
	if err != nil || len(next) != 1 || next[0].MessageID != second.ID {
		t.Fatalf("next page: %v", err)
	}
	keys := []domain.RestoredKey{{MessageID: first.ID, Key: "new-one"}, {MessageID: second.ID, Key: "new-two"}}
	stale := scope
	stale.TargetFingerprint = "stale"
	if err := store.RestoreMessageKeys(ctx, stale, keys); !errors.Is(err, domain.ErrKeyMismatch) {
		t.Fatalf("rotation: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE chat_members SET visible_from_seq=$1 WHERE user_id=$2`, next[0].Seq, a); err != nil {
		t.Fatal(err)
	}
	if err := store.RestoreMessageKeys(ctx, scope, keys); !errors.Is(err, domain.ErrMessageNotFound) {
		t.Fatalf("visibility: %v", err)
	}
	if item, err := store.GetDeviceMessage(ctx, second.ID, a, dst); err != nil || item.Key != nil {
		t.Fatalf("partial write: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE chat_members SET visible_from_seq=0 WHERE user_id=$1`, a); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := store.RestoreMessageKeys(ctx, scope, keys); err != nil {
			t.Fatal(err)
		}
	}
	keys[0].Key = "different"
	if err := store.RestoreMessageKeys(ctx, scope, keys); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("overwrite: %v", err)
	}
	if page, err := store.ListRecoveryMessages(ctx, scope, 0, 10); err != nil || len(page) != 0 {
		t.Fatalf("remaining messages: %v", err)
	}
	got, err := store.GetDeviceMessage(ctx, first.ID, a, dst)
	if err != nil || got.Key == nil || got.Key.Key != "new-one" || got.Message.Data != first.Data || got.Message.Seq != page[0].Seq || got.Status != domain.MessageStatus("sent") {
		t.Fatalf("history after recovery: %v", err)
	}
	if _, dup, err := store.SaveEncryptedMessage(ctx, first); err != nil || !dup {
		t.Fatalf("original send replay: %v", err)
	}
	var events int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM device_events`).Scan(&events); err != nil || events != 0 {
		t.Fatalf("unexpected events: %d %v", events, err)
	}
}
