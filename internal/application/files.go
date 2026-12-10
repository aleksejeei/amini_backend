package application

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"amini/internal/domain"

	"github.com/google/uuid"
)

type FileService struct {
	files        domain.FileRepository
	storage      domain.FileStorage
	chats        domain.ChatRepository
	maxBytes     int64
	allowedTypes map[string]bool
}

type UploadFileInput struct {
	UserID       string
	ChatID       string
	DeclaredType string
	Reader       io.Reader
}

func NewFileService(files domain.FileRepository, storage domain.FileStorage, chats domain.ChatRepository, maxBytes int64, allowedTypes []string) *FileService {
	allowed := make(map[string]bool, len(allowedTypes))
	for _, fileType := range allowedTypes {
		allowed[strings.ToLower(strings.TrimSpace(fileType))] = true
	}
	return &FileService{files: files, storage: storage, chats: chats, maxBytes: maxBytes, allowedTypes: allowed}
}

func (s *FileService) Upload(ctx context.Context, input UploadFileInput) (domain.File, error) {
	if input.Reader == nil {
		return domain.File{}, domain.NewValidationError("file", "is required")
	}
	if err := validateChatID(strings.TrimSpace(input.ChatID)); err != nil {
		return domain.File{}, err
	}
	chatID := strings.TrimSpace(input.ChatID)
	if _, err := s.chats.GetChatForUser(ctx, chatID, input.UserID); err != nil {
		return domain.File{}, err
	}
	declaredType := strings.ToLower(strings.TrimSpace(input.DeclaredType))
	if declaredType == "" {
		return domain.File{}, domain.NewValidationError("declared_type", "is required")
	}
	if len(s.allowedTypes) > 0 && !s.allowedTypes[declaredType] {
		return domain.File{}, domain.ErrUnsupportedFileType
	}

	fileID := uuid.NewString()
	storagePath := fileID
	reader := io.LimitReader(input.Reader, s.maxBytes+1)
	written, err := s.storage.Save(ctx, storagePath, reader)
	if err != nil {
		return domain.File{}, err
	}
	if written > s.maxBytes {
		_ = s.storage.Delete(ctx, storagePath)
		return domain.File{}, domain.ErrFileTooLarge
	}
	file := domain.File{
		ID:          fileID,
		OwnerID:     input.UserID,
		ChatID:      chatID,
		Size:        written,
		StoragePath: storagePath,
		CreatedAt:   time.Now().UTC(),
	}
	if err := s.files.CreateFile(ctx, file); err != nil {
		_ = s.storage.Delete(ctx, storagePath)
		return domain.File{}, err
	}
	return file, nil
}

func (s *FileService) Download(ctx context.Context, userID, fileID string) (domain.File, io.ReadCloser, error) {
	if err := validateUUID(strings.TrimSpace(fileID), "file_id"); err != nil {
		return domain.File{}, nil, err
	}
	file, err := s.files.GetFileForUser(ctx, fileID, userID)
	if err != nil {
		return domain.File{}, nil, err
	}
	reader, err := s.storage.Open(ctx, file.StoragePath)
	if err != nil {
		return domain.File{}, nil, err
	}
	return file, reader, nil
}

func (s *FileService) CleanupExpired(ctx context.Context, before time.Time, batchSize int) error {
	files, err := s.files.ListExpiredFiles(ctx, before, batchSize)
	if err != nil {
		return err
	}
	for _, file := range files {
		if err := s.storage.Delete(ctx, file.StoragePath); err != nil {
			return fmt.Errorf("delete expired file blob: %w", err)
		}
		if err := s.files.DeleteFile(ctx, file.ID); err != nil {
			return fmt.Errorf("delete expired file metadata: %w", err)
		}
	}
	return nil
}
