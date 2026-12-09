package application

import (
	"context"
	"encoding/json"
	"time"

	"amini/internal/domain"
)

type PersistentRealtimePublisher struct {
	syncRepo domain.SyncEventRepository
	inner    domain.RealtimePublisher
}

func NewPersistentRealtimePublisher(syncRepo domain.SyncEventRepository, inner domain.RealtimePublisher) *PersistentRealtimePublisher {
	return &PersistentRealtimePublisher{syncRepo: syncRepo, inner: inner}
}

func (p *PersistentRealtimePublisher) PublishToDevice(deviceID string, event domain.RealtimeEvent) {
	payload, err := json.Marshal(event.Payload)
	if err == nil && p.syncRepo != nil {
		_, _ = p.syncRepo.AppendDeviceEvent(context.Background(), deviceID, event.Type, payload, time.Now().UTC())
	}
	if p.inner != nil {
		p.inner.PublishToDevice(deviceID, event)
	}
}

func (p *PersistentRealtimePublisher) PublishLiveToDevice(deviceID string, event domain.RealtimeEvent) {
	if p.inner != nil {
		p.inner.PublishToDevice(deviceID, event)
	}
}

func (p *PersistentRealtimePublisher) DisconnectDevice(deviceID, reason string) {
	if p.inner != nil {
		p.inner.DisconnectDevice(deviceID, reason)
	}
}

func (p *PersistentRealtimePublisher) DisconnectUser(userID, reason string) {
	if p.inner != nil {
		p.inner.DisconnectUser(userID, reason)
	}
}

type SyncService struct{ syncRepo domain.SyncEventRepository }

func NewSyncService(syncRepo domain.SyncEventRepository) *SyncService {
	return &SyncService{syncRepo: syncRepo}
}
func (s *SyncService) EventsSince(ctx context.Context, deviceID string, since int64, limit int) ([]domain.SyncEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	return s.syncRepo.ListDeviceEvents(ctx, deviceID, since, limit)
}
