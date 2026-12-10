package application

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"amini/internal/domain"
)

type SyncEventService struct {
	events    domain.SyncEventRepository
	publisher domain.RealtimePublisher
}

func NewSyncEventService(events domain.SyncEventRepository, publisher ...domain.RealtimePublisher) *SyncEventService {
	service := &SyncEventService{events: events}
	if len(publisher) > 0 {
		service.publisher = publisher[0]
	}
	return service
}

func (s *SyncEventService) SetRealtimePublisher(publisher domain.RealtimePublisher) {
	s.publisher = publisher
}

func (s *SyncEventService) PublishToDevice(ctx context.Context, deviceID, eventType string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal sync event payload: %w", err)
	}
	_, err = s.events.AppendDeviceEvent(ctx, deviceID, eventType, raw, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("append sync event: %w", err)
	}
	if s.publisher != nil {
		s.publisher.PublishToDevice(deviceID, domain.RealtimeEvent{Type: eventType, Payload: json.RawMessage(raw)})
	}
	return nil
}

func (s *SyncEventService) PublishToDevices(ctx context.Context, deviceIDs []string, eventType string, payload any) error {
	for _, deviceID := range deviceIDs {
		if err := s.PublishToDevice(ctx, deviceID, eventType, payload); err != nil {
			return err
		}
	}
	return nil
}

func PublishLiveEvents(publisher domain.RealtimePublisher, events []domain.NewDeviceEventRecord) {
	if publisher == nil {
		return
	}
	for _, event := range events {
		publisher.PublishToDevice(event.DeviceID, domain.RealtimeEvent{Type: event.EventType, Payload: event.Payload})
	}
}
