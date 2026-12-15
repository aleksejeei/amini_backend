package postgresstore

import (
	"context"
	"errors"
	"testing"
	"time"

	"amini/internal/domain"

	"github.com/google/uuid"
)

func TestCreateSessionWithNewDeviceCountsOnlyUnrevokedDevices(t *testing.T) {
	store, pool := integrationStore(t)
	ctx := context.Background()
	userID := createIntegrationUser(t, pool, "device-limit")

	createDevice := func(name string) (domain.Device, error) {
		now := time.Now().UTC()
		deviceID := uuid.NewString()
		sessionID := uuid.NewString()
		device, _, err := store.CreateSessionWithNewDevice(ctx, domain.NewDeviceRecord{
			ID:         deviceID,
			UserID:     userID,
			Name:       name,
			CreatedAt:  now,
			LastSeenAt: now,
		}, domain.NewSessionRecord{
			ID:                sessionID,
			UserID:            userID,
			DeviceID:          deviceID,
			CreatedAt:         now,
			LastSeenAt:        now,
			AbsoluteExpiresAt: now.Add(time.Hour),
		}, domain.NewRefreshTokenRecord{
			ID:        uuid.NewString(),
			SessionID: sessionID,
			TokenHash: uuid.NewString(),
			CreatedAt: now,
			ExpiresAt: now.Add(time.Hour),
		})
		return device, err
	}

	devices := make([]domain.Device, 0, 5)
	for i := 0; i < 5; i++ {
		device, err := createDevice("device")
		if err != nil {
			t.Fatalf("create device %d: %v", i, err)
		}
		devices = append(devices, device)
	}

	if _, err := createDevice("over-limit"); !errors.Is(err, domain.ErrDeviceLimitExceeded) {
		t.Fatalf("sixth active device error=%v, want %v", err, domain.ErrDeviceLimitExceeded)
	}

	for i := 0; i < 3; i++ {
		revoked, err := store.RevokeDeviceAndSessions(ctx, userID, devices[i].ID, "test", time.Now().UTC())
		if err != nil {
			t.Fatalf("revoke device %d: %v", i, err)
		}
		if revoked.RevokedAt == nil {
			t.Fatalf("device %d was not marked revoked", i)
		}
	}

	if _, err := createDevice("after-revoke"); err != nil {
		t.Fatalf("create device after revoking three of five: %v", err)
	}

	var activeDevices int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM devices WHERE user_id=$1::uuid AND revoked_at IS NULL`, userID).Scan(&activeDevices); err != nil {
		t.Fatalf("count active devices: %v", err)
	}
	if activeDevices != 3 {
		t.Fatalf("active devices=%d, want 3", activeDevices)
	}
}
