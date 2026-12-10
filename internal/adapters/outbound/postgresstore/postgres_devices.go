package postgresstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"amini/internal/domain"

	"github.com/jackc/pgx/v5"
)

const deviceColumns = `id::text, user_id::text, name, COALESCE(pubkey, ''), key_algorithm, COALESCE(fingerprint, ''), created_at, updated_at, last_seen_at, revoked_at`

func scanDevice(scanner rowScanner) (domain.Device, error) {
	var device domain.Device
	err := scanner.Scan(
		&device.ID,
		&device.UserID,
		&device.Name,
		&device.PublicKey,
		&device.KeyAlgorithm,
		&device.Fingerprint,
		&device.CreatedAt,
		&device.UpdatedAt,
		&device.LastSeenAt,
		&device.RevokedAt,
	)
	return device, err
}

func (s *Store) CreateSessionWithNewDevice(ctx context.Context, deviceRecord domain.NewDeviceRecord, session domain.NewSessionRecord, refreshToken domain.NewRefreshTokenRecord) (domain.Device, domain.AuthSession, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.Device{}, domain.AuthSession{}, fmt.Errorf("begin create device session transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var userStatus string
	err = tx.QueryRow(ctx, `SELECT status FROM users WHERE id = $1::uuid FOR UPDATE`, deviceRecord.UserID).Scan(&userStatus)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Device{}, domain.AuthSession{}, domain.ErrUserNotFound
		}
		return domain.Device{}, domain.AuthSession{}, fmt.Errorf("lock user for device creation: %w", err)
	}
	if userStatus != string(domain.UserStatusActive) {
		return domain.Device{}, domain.AuthSession{}, domain.ErrUserInactive
	}

	var activeDevices int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM devices WHERE user_id = $1::uuid AND revoked_at IS NULL`, deviceRecord.UserID).Scan(&activeDevices); err != nil {
		return domain.Device{}, domain.AuthSession{}, fmt.Errorf("count active devices: %w", err)
	}
	if activeDevices >= 5 {
		return domain.Device{}, domain.AuthSession{}, domain.ErrDeviceLimitExceeded
	}

	device, err := scanDevice(tx.QueryRow(ctx, `
		INSERT INTO devices (id, user_id, name, created_at, last_seen_at)
		VALUES ($1::uuid, $2::uuid, $3, $4, $5)
		RETURNING `+deviceColumns,
		deviceRecord.ID,
		deviceRecord.UserID,
		deviceRecord.Name,
		deviceRecord.CreatedAt,
		deviceRecord.LastSeenAt,
	))
	if err != nil {
		return domain.Device{}, domain.AuthSession{}, fmt.Errorf("create device: %w", err)
	}

	authSession, err := insertSessionAndRefreshTx(ctx, tx, session, refreshToken)
	if err != nil {
		return domain.Device{}, domain.AuthSession{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Device{}, domain.AuthSession{}, fmt.Errorf("commit create device session: %w", err)
	}
	return device, authSession, nil
}

func (s *Store) CreateSessionWithExistingDevice(ctx context.Context, deviceID string, session domain.NewSessionRecord, refreshToken domain.NewRefreshTokenRecord) (domain.Device, domain.AuthSession, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.Device{}, domain.AuthSession{}, fmt.Errorf("begin existing device session transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	device, err := scanDevice(tx.QueryRow(ctx, `
		SELECT `+deviceColumns+`
		FROM devices
		WHERE id = $1::uuid
		FOR UPDATE
	`, deviceID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Device{}, domain.AuthSession{}, domain.ErrDeviceNotFound
		}
		return domain.Device{}, domain.AuthSession{}, fmt.Errorf("lock device: %w", err)
	}
	if device.UserID != session.UserID {
		return domain.Device{}, domain.AuthSession{}, domain.ErrDeviceNotFound
	}
	if device.RevokedAt != nil {
		return domain.Device{}, domain.AuthSession{}, domain.ErrDeviceRevoked
	}

	if _, err := tx.Exec(ctx, `UPDATE devices SET last_seen_at = $2, updated_at = now() WHERE id = $1::uuid`, deviceID, session.LastSeenAt); err != nil {
		return domain.Device{}, domain.AuthSession{}, fmt.Errorf("touch device: %w", err)
	}
	authSession, err := insertSessionAndRefreshTx(ctx, tx, session, refreshToken)
	if err != nil {
		return domain.Device{}, domain.AuthSession{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Device{}, domain.AuthSession{}, fmt.Errorf("commit existing device session: %w", err)
	}
	device.LastSeenAt = &session.LastSeenAt
	return device, authSession, nil
}

func (s *Store) ListDevicesByUser(ctx context.Context, userID string) ([]domain.Device, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+deviceColumns+`
		FROM devices
		WHERE user_id = $1::uuid
		ORDER BY created_at, id
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list devices: %w", err)
	}
	defer rows.Close()

	devices := make([]domain.Device, 0)
	for rows.Next() {
		device, err := scanDevice(rows)
		if err != nil {
			return nil, fmt.Errorf("scan device: %w", err)
		}
		devices = append(devices, device)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate devices: %w", err)
	}
	return devices, nil
}

func (s *Store) ListActiveDevicesByUser(ctx context.Context, userID string) ([]domain.Device, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+deviceColumns+`
		FROM devices
		WHERE user_id = $1::uuid AND revoked_at IS NULL
		ORDER BY created_at, id
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list active devices: %w", err)
	}
	defer rows.Close()

	devices := make([]domain.Device, 0)
	for rows.Next() {
		device, err := scanDevice(rows)
		if err != nil {
			return nil, fmt.Errorf("scan active device: %w", err)
		}
		devices = append(devices, device)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active devices: %w", err)
	}
	return devices, nil
}

func (s *Store) RegisterDeviceKey(ctx context.Context, userID, deviceID, publicKey, fingerprint string) (domain.Device, error) {
	device, err := scanDevice(s.pool.QueryRow(ctx, `
		UPDATE devices
		SET pubkey = $3,
		    fingerprint = $4,
		    updated_at = now()
		WHERE id = $1::uuid AND user_id = $2::uuid AND revoked_at IS NULL
		RETURNING `+deviceColumns,
		deviceID, userID, publicKey, fingerprint,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Device{}, domain.ErrDeviceNotFound
		}
		return domain.Device{}, fmt.Errorf("register device key: %w", err)
	}
	return device, nil
}

func (s *Store) RenameDevice(ctx context.Context, userID, deviceID, name string) (domain.Device, error) {
	device, err := scanDevice(s.pool.QueryRow(ctx, `
		UPDATE devices
		SET name = $3,
		    updated_at = now()
		WHERE id = $1::uuid AND user_id = $2::uuid AND revoked_at IS NULL
		RETURNING `+deviceColumns,
		deviceID, userID, name,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Device{}, domain.ErrDeviceNotFound
		}
		return domain.Device{}, fmt.Errorf("rename device: %w", err)
	}
	return device, nil
}

func (s *Store) RevokeDeviceAndSessions(ctx context.Context, userID, deviceID, reason string, revokedAt time.Time) (domain.Device, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.Device{}, fmt.Errorf("begin revoke device transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	device, err := scanDevice(tx.QueryRow(ctx, `
		UPDATE devices
		SET revoked_at = COALESCE(revoked_at, $3),
		    updated_at = now()
		WHERE id = $1::uuid AND user_id = $2::uuid
		RETURNING `+deviceColumns,
		deviceID, userID, revokedAt,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Device{}, domain.ErrDeviceNotFound
		}
		return domain.Device{}, fmt.Errorf("revoke device: %w", err)
	}
	if err := revokeSessionsForDeviceTx(ctx, tx, deviceID, reason, revokedAt); err != nil {
		return domain.Device{}, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM push_subscriptions WHERE device_id = $1::uuid`, deviceID); err != nil {
		return domain.Device{}, fmt.Errorf("delete device push subscriptions: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Device{}, fmt.Errorf("commit revoke device: %w", err)
	}
	return device, nil
}
