package postgresstore

import (
	"context"
	"errors"
	"fmt"

	"amini/internal/domain"

	"github.com/jackc/pgx/v5"
)

func scanKeyBackup(scanner rowScanner) (domain.KeyBackup, error) {
	var backup domain.KeyBackup
	err := scanner.Scan(&backup.DeviceID, &backup.UserID, &backup.Blob, &backup.CreatedAt, &backup.UpdatedAt)
	return backup, err
}

const keyBackupColumns = `device_id::text, user_id::text, encrypted_blob, created_at, updated_at`

func (s *Store) UpsertKeyBackup(ctx context.Context, backup domain.KeyBackup) (domain.KeyBackup, error) {
	stored, err := scanKeyBackup(s.pool.QueryRow(ctx, `
		INSERT INTO key_backups (device_id, user_id, encrypted_blob, created_at, updated_at)
		VALUES ($1::uuid,$2::uuid,$3,$4,$4)
		ON CONFLICT (device_id) DO UPDATE SET
			encrypted_blob = EXCLUDED.encrypted_blob,
			updated_at = now()
		RETURNING `+keyBackupColumns,
		backup.DeviceID, backup.UserID, backup.Blob, backup.CreatedAt,
	))
	if err != nil {
		return domain.KeyBackup{}, fmt.Errorf("upsert key backup: %w", err)
	}
	return stored, nil
}

func (s *Store) GetKeyBackup(ctx context.Context, userID, deviceID string) (domain.KeyBackup, error) {
	backup, err := scanKeyBackup(s.pool.QueryRow(ctx, `
		SELECT `+keyBackupColumns+`
		FROM key_backups
		WHERE user_id = $1::uuid AND device_id = $2::uuid
	`, userID, deviceID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.KeyBackup{}, domain.ErrKeyBackupNotFound
		}
		return domain.KeyBackup{}, fmt.Errorf("get key backup: %w", err)
	}
	return backup, nil
}

func (s *Store) ListKeyBackupsByUser(ctx context.Context, userID string) ([]domain.KeyBackup, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+keyBackupColumns+`
		FROM key_backups
		WHERE user_id = $1::uuid
		ORDER BY updated_at DESC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list key backups: %w", err)
	}
	defer rows.Close()
	items := make([]domain.KeyBackup, 0)
	for rows.Next() {
		item, err := scanKeyBackup(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) DeleteKeyBackup(ctx context.Context, userID, deviceID string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM key_backups WHERE user_id = $1::uuid AND device_id = $2::uuid`, userID, deviceID)
	if err != nil {
		return fmt.Errorf("delete key backup: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrKeyBackupNotFound
	}
	return nil
}
