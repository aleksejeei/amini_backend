package application

import (
	"context"
	"encoding/base64"
	"strings"
	"time"

	"amini/internal/domain"
)

type KeyBackupService struct {
	backups domain.KeyBackupRepository
	devices domain.DeviceRepository
	maxSize int64
}

func NewKeyBackupService(backups domain.KeyBackupRepository, devices domain.DeviceRepository, maxSize int64) *KeyBackupService {
	return &KeyBackupService{backups: backups, devices: devices, maxSize: maxSize}
}

func (s *KeyBackupService) Upsert(ctx context.Context, userID, deviceID, encodedBlob string) (domain.KeyBackup, error) {
	if err := validateUUID(strings.TrimSpace(deviceID), "device_id"); err != nil {
		return domain.KeyBackup{}, err
	}
	if strings.TrimSpace(encodedBlob) == "" {
		return domain.KeyBackup{}, domain.NewValidationError("encrypted_blob", "is required")
	}
	blob, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encodedBlob))
	if err != nil {
		return domain.KeyBackup{}, domain.NewValidationError("encrypted_blob", "must be canonical base64")
	}
	if int64(len(blob)) > s.maxSize {
		return domain.KeyBackup{}, domain.NewValidationError("encrypted_blob", "exceeds maximum backup size")
	}
	if err := s.ensureDeviceOwned(ctx, userID, deviceID); err != nil {
		return domain.KeyBackup{}, err
	}
	return s.backups.UpsertKeyBackup(ctx, domain.KeyBackup{DeviceID: deviceID, UserID: userID, Blob: blob, CreatedAt: time.Now().UTC()})
}

func (s *KeyBackupService) List(ctx context.Context, userID string) ([]domain.KeyBackup, error) {
	return s.backups.ListKeyBackupsByUser(ctx, userID)
}

func (s *KeyBackupService) Delete(ctx context.Context, userID, deviceID string) error {
	if err := validateUUID(strings.TrimSpace(deviceID), "device_id"); err != nil {
		return err
	}
	return s.backups.DeleteKeyBackup(ctx, userID, deviceID)
}

func (s *KeyBackupService) ensureDeviceOwned(ctx context.Context, userID, deviceID string) error {
	devices, err := s.devices.ListDevicesByUser(ctx, userID)
	if err != nil {
		return err
	}
	for _, device := range devices {
		if device.ID == deviceID {
			return nil
		}
	}
	return domain.ErrDeviceNotFound
}
