package postgresstore

import (
	"context"
	"errors"
	"fmt"

	"amini/internal/domain"

	"github.com/jackc/pgx/v5"
)

func (s *Store) GetLastSyncSeq(ctx context.Context, deviceID string) (int64, error) {
	var seq int64
	err := s.pool.QueryRow(ctx, `SELECT last_seq FROM device_sync_counters WHERE device_id = $1`, deviceID).Scan(&seq)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("get device sync sequence: %w", err)
	}
	return seq, nil
}

var _ domain.SyncRepository = (*Store)(nil)
