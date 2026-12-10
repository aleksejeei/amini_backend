package postgresstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"amini/internal/domain"

	"github.com/jackc/pgx/v5"
)

func scanFile(scanner rowScanner) (domain.File, error) {
	var file domain.File
	err := scanner.Scan(&file.ID, &file.OwnerID, &file.ChatID, &file.Size, &file.StoragePath, &file.CreatedAt)
	return file, err
}

const fileColumns = `id::text, owner_id::text, chat_id, size, storage_path, created_at`

func (s *Store) CreateFile(ctx context.Context, file domain.File) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO files (id, owner_id, chat_id, size, storage_path, created_at)
		VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6)
	`, file.ID, file.OwnerID, file.ChatID, file.Size, file.StoragePath, file.CreatedAt)
	if err != nil {
		return fmt.Errorf("create file metadata: %w", err)
	}
	return nil
}

func (s *Store) GetFileForUser(ctx context.Context, fileID, userID string) (domain.File, error) {
	file, err := scanFile(s.pool.QueryRow(ctx, `
		SELECT f.id::text, f.owner_id::text, f.chat_id, f.size, f.storage_path, f.created_at
		FROM files f
		JOIN chat_members cm ON cm.chat_id = f.chat_id AND cm.user_id = $2::uuid AND cm.left_at IS NULL
		WHERE f.id = $1::uuid
	`, fileID, userID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.File{}, domain.ErrFileNotFound
		}
		return domain.File{}, fmt.Errorf("get file: %w", err)
	}
	return file, nil
}

func (s *Store) ListExpiredFiles(ctx context.Context, before time.Time, limit int) ([]domain.File, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+fileColumns+`
		FROM files
		WHERE created_at < $1
		ORDER BY created_at
		LIMIT $2
	`, before, limit)
	if err != nil {
		return nil, fmt.Errorf("list expired files: %w", err)
	}
	defer rows.Close()
	files := make([]domain.File, 0)
	for rows.Next() {
		file, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, rows.Err()
}

func (s *Store) DeleteFile(ctx context.Context, fileID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM files WHERE id = $1::uuid`, fileID)
	if err != nil {
		return fmt.Errorf("delete file metadata: %w", err)
	}
	return nil
}
