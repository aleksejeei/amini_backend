package application

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"amini/internal/domain"
)

type fakeSyncEventRepository struct {
	lastLimit int
	events    []domain.SyncEvent
}

func (r *fakeSyncEventRepository) AppendDeviceEvent(context.Context, string, string, json.RawMessage, time.Time) (int64, error) {
	return 0, nil
}

func (r *fakeSyncEventRepository) ListDeviceEvents(_ context.Context, _ string, _ int64, limit int) ([]domain.SyncEvent, error) {
	r.lastLimit = limit
	return r.events, nil
}

func TestEventsSincePassesLookaheadLimitToRepository(t *testing.T) {
	repo := &fakeSyncEventRepository{}
	service := NewSyncService(repo)
	ctx := context.Background()

	for _, limit := range []int{1, 200, 500, 501} {
		if _, err := service.EventsSince(ctx, "device-id", 0, limit); err != nil {
			t.Fatalf("EventsSince(%d): %v", limit, err)
		}
		if repo.lastLimit != limit {
			t.Fatalf("EventsSince(%d) must pass the requested limit to the repository, got %d", limit, repo.lastLimit)
		}
	}
}

func TestEventsSinceDefaultsNonPositiveLimit(t *testing.T) {
	repo := &fakeSyncEventRepository{}
	service := NewSyncService(repo)

	if _, err := service.EventsSince(context.Background(), "device-id", 0, 0); err != nil {
		t.Fatalf("EventsSince(0): %v", err)
	}
	if repo.lastLimit != 200 {
		t.Fatalf("non-positive limit must fall back to the default page size 200, got %d", repo.lastLimit)
	}
}
