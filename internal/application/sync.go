package application

import (
	"context"

	"amini/internal/domain"
)

type SyncService struct {
	syncRepo domain.SyncEventRepository
}

func NewSyncService(syncRepo domain.SyncEventRepository) *SyncService {
	return &SyncService{syncRepo: syncRepo}
}

func (s *SyncService) EventsSince(ctx context.Context, deviceID string, since int64, limit int) ([]domain.SyncEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	return s.syncRepo.ListDeviceEvents(ctx, deviceID, since, limit)
}

func (s *SyncService) LastSeq(ctx context.Context, deviceID string) (int64, error) {
	if reader, ok := s.syncRepo.(domain.SyncRepository); ok {
		return reader.GetLastSyncSeq(ctx, deviceID)
	}
	return 0, nil
}
