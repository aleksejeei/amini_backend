package postgresstore

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"amini/internal/application"
)

func TestSyncPaginationDeliversEveryEventExactlyOnce(t *testing.T) {
	store, pool := integrationStore(t)
	ctx := context.Background()
	userID := createIntegrationUser(t, pool, "syncuser")
	deviceID := createIntegrationDevice(t, pool, userID, "sync device")

	const totalEvents = 501
	for index := 0; index < totalEvents; index++ {
		payload := json.RawMessage(`{"index":` + strconv.Itoa(index) + `}`)
		if _, err := store.AppendDeviceEvent(ctx, deviceID, "unread_update", payload, time.Now().UTC()); err != nil {
			t.Fatalf("append device event %d: %v", index, err)
		}
	}

	service := application.NewSyncService(store)
	seen := make(map[int64]bool)
	sinceSeq := int64(0)
	pages := 0
	for {
		const pageLimit = 500
		events, err := service.EventsSince(ctx, deviceID, sinceSeq, pageLimit+1)
		if err != nil {
			t.Fatalf("list sync events: %v", err)
		}
		hasMore := len(events) > pageLimit
		if hasMore {
			events = events[:pageLimit]
		}
		for _, event := range events {
			if seen[event.Seq] {
				t.Fatalf("event seq=%d delivered twice", event.Seq)
			}
			seen[event.Seq] = true
			sinceSeq = event.Seq
		}
		pages++
		if pages > 4 {
			t.Fatalf("pagination did not terminate after %d pages", pages)
		}
		if !hasMore {
			break
		}
	}
	if len(seen) != totalEvents {
		t.Fatalf("delivered %d events, want %d", len(seen), totalEvents)
	}
}
