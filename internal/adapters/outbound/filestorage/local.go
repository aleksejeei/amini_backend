package filestorage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"amini/internal/domain"
)

type LocalStorage struct {
	root string
}

func NewLocalStorage(root string) (*LocalStorage, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("file storage root is empty")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create file storage root: %w", err)
	}
	return &LocalStorage{root: root}, nil
}

func (s *LocalStorage) Save(ctx context.Context, storagePath string, reader io.Reader) (int64, error) {
	path, err := s.resolve(storagePath)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return 0, fmt.Errorf("create file storage directory: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".upload-*")
	if err != nil {
		return 0, fmt.Errorf("create temporary upload file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	written, copyErr := copyWithContext(ctx, tmp, reader)
	closeErr := tmp.Close()
	if copyErr != nil {
		return written, fmt.Errorf("write encrypted file blob: %w", copyErr)
	}
	if closeErr != nil {
		return written, fmt.Errorf("close encrypted file blob: %w", closeErr)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return written, fmt.Errorf("commit encrypted file blob: %w", err)
	}
	return written, nil
}

func (s *LocalStorage) Open(ctx context.Context, storagePath string) (io.ReadCloser, error) {
	_ = ctx
	path, err := s.resolve(storagePath)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, domain.ErrFileNotFound
		}
		return nil, fmt.Errorf("open encrypted file blob: %w", err)
	}
	return file, nil
}

func (s *LocalStorage) Delete(ctx context.Context, storagePath string) error {
	_ = ctx
	path, err := s.resolve(storagePath)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete encrypted file blob: %w", err)
	}
	return nil
}

func (s *LocalStorage) resolve(storagePath string) (string, error) {
	if storagePath == "" || filepath.IsAbs(storagePath) || strings.Contains(storagePath, "\x00") {
		return "", errors.New("invalid file storage path")
	}
	clean := filepath.Clean(storagePath)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || strings.ContainsRune(clean, os.PathSeparator) && strings.HasPrefix(clean, string(os.PathSeparator)) {
		return "", errors.New("invalid file storage path")
	}
	root, err := filepath.Abs(s.root)
	if err != nil {
		return "", err
	}
	path, err := filepath.Abs(filepath.Join(root, clean))
	if err != nil {
		return "", err
	}
	if path != root && !strings.HasPrefix(path, root+string(filepath.Separator)) {
		return "", errors.New("file storage path escapes root")
	}
	return path, nil
}

func copyWithContext(ctx context.Context, writer io.Writer, reader io.Reader) (int64, error) {
	buffer := make([]byte, 64*1024)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		n, readErr := reader.Read(buffer)
		if n > 0 {
			m, writeErr := writer.Write(buffer[:n])
			written += int64(m)
			if writeErr != nil {
				return written, writeErr
			}
			if m != n {
				return written, io.ErrShortWrite
			}
		}
		if readErr == io.EOF {
			return written, nil
		}
		if readErr != nil {
			return written, readErr
		}
	}
}

var _ domain.FileStorage = (*LocalStorage)(nil)
