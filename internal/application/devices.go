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
}

type RotateDeviceKeyInput struct {
	UserID       string
	DeviceID     string
	Name         string
	PublicKey    string
	KeyAlgorithm string
	Security     domain.SecurityContext
}

func NewDeviceService(devices domain.DeviceRepository, users domain.UserRepository, audit *AuditService, publisher ...domain.RealtimePublisher) *DeviceService {
	service := &DeviceService{devices: devices, users: users, audit: audit}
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
	return s.devices.ListActiveDevicesByUser(ctx, userID)
}

func (s *DeviceService) RotateCurrentDeviceKey(ctx context.Context, input RotateDeviceKeyInput) (domain.Device, error) {
	if input.UserID == "" || input.DeviceID == "" {
		return domain.Device{}, domain.ErrInvalidToken
	}
	name := strings.TrimSpace(input.Name)
	publicKey := strings.TrimSpace(input.PublicKey)
	algorithm := strings.TrimSpace(input.KeyAlgorithm)

	violations := make([]domain.FieldViolation, 0, 2)
	if name != "" {
		if err := validateDeviceName(name); err != nil {
			if validationErr, ok := err.(*domain.ValidationError); ok {
				violations = append(violations, validationErr.Violations...)
			}
		}
	}
	fingerprint, err := validateRSAPublicKey(publicKey, algorithm)
	if err != nil {
		if validationErr, ok := err.(*domain.ValidationError); ok {
			violations = append(violations, validationErr.Violations...)
		} else {
			return domain.Device{}, err
		}
	}
	if len(violations) > 0 {
		return domain.Device{}, domain.NewValidationErrors(violations)
	}

	device, err := s.devices.RotateDeviceKey(ctx, input.UserID, input.DeviceID, name, publicKey, algorithm, fingerprint)
	if err != nil {
		return domain.Device{}, err
	}
	s.recordDeviceAudit(ctx, input.Security, input.UserID, input.DeviceID, "device.key_rotated", device.ID, AuditResultSuccess, nil)
	s.publishDeviceEvent(ctx, input.UserID, "key_changed", map[string]any{"device_id": device.ID, "fingerprint": device.KeyFingerprint, "algorithm": device.KeyAlgorithm})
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
	s.publishDeviceEvent(ctx, userID, "device_revoked", map[string]any{"device_id": deviceID})
	if s.publisher != nil {
		s.publisher.DisconnectDevice(deviceID, "device revoked")
	}
	return nil
}

func (s *DeviceService) publishDeviceEvent(ctx context.Context, userID, eventType string, payload map[string]any) {
	if s.publisher == nil {
		return
	}
	devices, err := s.devices.ListActiveDevicesByUser(ctx, userID)
	if err != nil {
		return
	}
	for _, device := range devices {
		s.publisher.PublishToDevice(device.ID, domain.RealtimeEvent{Type: eventType, Payload: payload})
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
