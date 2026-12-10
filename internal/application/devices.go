package application

import (
	"context"
	"strings"
	"time"

	"amini/internal/domain"
)

type DeviceService struct {
	devices   domain.DeviceRepository
	users     domain.UserRepository
	audit     *AuditService
	publisher domain.RealtimePublisher
	events    *SyncEventService
}

type RegisterDeviceKeyInput struct {
	UserID    string
	DeviceID  string
	PublicKey string
	Security  domain.SecurityContext
}

func NewDeviceService(devices domain.DeviceRepository, users domain.UserRepository, audit *AuditService, events *SyncEventService, publisher ...domain.RealtimePublisher) *DeviceService {
	service := &DeviceService{devices: devices, users: users, audit: audit, events: events}
	if len(publisher) > 0 {
		service.publisher = publisher[0]
	}
	return service
}

func (s *DeviceService) ListDevices(ctx context.Context, userID string) ([]domain.Device, error) {
	return s.devices.ListDevicesByUser(ctx, userID)
}

func (s *DeviceService) ListActiveKeys(ctx context.Context, userID string) ([]domain.Device, error) {
	if err := validateUUID(userID, "user_id"); err != nil {
		return nil, err
	}
	user, err := s.users.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user.Status != domain.UserStatusActive {
		return nil, domain.ErrUserNotFound
	}
	devices, err := s.devices.ListActiveDevicesByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	withKeys := make([]domain.Device, 0, len(devices))
	for _, device := range devices {
		if device.HasKey() {
			withKeys = append(withKeys, device)
		}
	}
	return withKeys, nil
}

func (s *DeviceService) RegisterDeviceKey(ctx context.Context, input RegisterDeviceKeyInput) (domain.Device, error) {
	if input.UserID == "" || input.DeviceID == "" {
		return domain.Device{}, domain.ErrInvalidToken
	}
	publicKey := strings.TrimSpace(input.PublicKey)
	fingerprint, err := validateRSAPublicKey(publicKey)
	if err != nil {
		return domain.Device{}, err
	}

	hadKey := false
	existingDevices, listErr := s.devices.ListDevicesByUser(ctx, input.UserID)
	if listErr == nil {
		for _, existing := range existingDevices {
			if existing.ID == input.DeviceID {
				hadKey = existing.HasKey()
				break
			}
		}
	}

	device, err := s.devices.RegisterDeviceKey(ctx, input.UserID, input.DeviceID, publicKey, fingerprint)
	if err != nil {
		return domain.Device{}, err
	}
	eventType := "device.key_registered"
	changeType := "key_registered"
	if hadKey {
		eventType = "device.key_rotated"
		changeType = "key_changed"
	}
	s.recordDeviceAudit(ctx, input.Security, input.UserID, input.DeviceID, eventType, device.ID, AuditResultSuccess, nil)
	s.publishDeviceEvent(ctx, input.UserID, map[string]any{
		"event":       changeType,
		"device_id":   device.ID,
		"fingerprint": device.Fingerprint,
	})
	return device, nil
}

func (s *DeviceService) RenameDevice(ctx context.Context, userID, deviceID, name string, securityContext domain.SecurityContext) (domain.Device, error) {
	name = strings.TrimSpace(name)
	if err := validateUUID(deviceID, "device_id"); err != nil {
		return domain.Device{}, err
	}
	if err := validateDeviceName(name); err != nil {
		return domain.Device{}, err
	}
	device, err := s.devices.RenameDevice(ctx, userID, deviceID, name)
	if err != nil {
		return domain.Device{}, err
	}
	s.recordDeviceAudit(ctx, securityContext, userID, deviceID, "device.renamed", deviceID, AuditResultSuccess, nil)
	return device, nil
}

func (s *DeviceService) RevokeDevice(ctx context.Context, userID, deviceID string, securityContext domain.SecurityContext) error {
	if err := validateUUID(deviceID, "device_id"); err != nil {
		return err
	}
	_, err := s.devices.RevokeDeviceAndSessions(ctx, userID, deviceID, "device_revoked", time.Now().UTC())
	if err != nil {
		return err
	}
	s.recordDeviceAudit(ctx, securityContext, userID, deviceID, "device.revoked", deviceID, AuditResultSuccess, nil)
	s.publishDeviceEvent(ctx, userID, map[string]any{"event": "device_revoked", "device_id": deviceID})
	if s.publisher != nil {
		s.publisher.DisconnectDevice(deviceID, "device revoked")
	}
	return nil
}

func (s *DeviceService) publishDeviceEvent(ctx context.Context, userID string, payload map[string]any) {
	devices, err := s.devices.ListActiveDevicesByUser(ctx, userID)
	if err != nil {
		return
	}
	deviceIDs := make([]string, 0, len(devices))
	for _, device := range devices {
		deviceIDs = append(deviceIDs, device.ID)
	}
	if s.events != nil {
		_ = s.events.PublishToDevices(ctx, deviceIDs, "device_event", payload)
		return
	}
	if s.publisher == nil {
		return
	}
	for _, deviceID := range deviceIDs {
		s.publisher.PublishToDevice(deviceID, domain.RealtimeEvent{Type: "device_event", Payload: payload})
	}
}

func (s *DeviceService) recordDeviceAudit(ctx context.Context, securityContext domain.SecurityContext, userID, actorDeviceID, eventType, objectID, result string, metadata map[string]any) {
	actorUserID, actorDeviceIDPtr := auditActor(userID, actorDeviceID)
	_ = s.audit.Record(ctx, domain.AuditEventInput{
		ActorUserID:   actorUserID,
		ActorDeviceID: actorDeviceIDPtr,
		EventType:     eventType,
		ObjectType:    "device",
		ObjectID:      objectID,
		Result:        result,
		SourceIP:      securityContext.IP,
		UserAgent:     securityContext.UserAgent,
		RequestID:     securityContext.RequestID,
		Metadata:      metadata,
	})
}
