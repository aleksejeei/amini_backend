package postgresstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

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

func appendDeviceEventTx(ctx context.Context, tx pgx.Tx, deviceID, eventType string, payload json.RawMessage, at time.Time) (int64, error) {
	if _, err := tx.Exec(ctx, `INSERT INTO device_sync_counters(device_id) VALUES($1) ON CONFLICT(device_id) DO NOTHING`, deviceID); err != nil {
		return 0, fmt.Errorf("ensure sync counter: %w", err)
	}
	var seq int64
	if err := tx.QueryRow(ctx, `UPDATE device_sync_counters SET last_seq=last_seq+1 WHERE device_id=$1 RETURNING last_seq`, deviceID).Scan(&seq); err != nil {
		return 0, fmt.Errorf("allocate sync sequence: %w", err)
	}
	if payload == nil {
		payload = json.RawMessage(`{}`)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO device_events(device_id,sync_seq,event_type,payload,created_at) VALUES($1,$2,$3,$4::jsonb,$5)`, deviceID, seq, eventType, string(payload), at); err != nil {
		return 0, fmt.Errorf("append device event: %w", err)
	}
	return seq, nil
}

func (s *Store) AppendDeviceEvent(ctx context.Context, deviceID, eventType string, payload json.RawMessage, at time.Time) (int64, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	seq, err := appendDeviceEventTx(ctx, tx, deviceID, eventType, payload, at)
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}
	return seq, nil
}

func (s *Store) ListDeviceEvents(ctx context.Context, deviceID string, sinceSeq int64, limit int) ([]domain.SyncEvent, error) {
	rows, err := s.pool.Query(ctx, `SELECT device_id,sync_seq,event_type,payload,created_at FROM device_events WHERE device_id=$1 AND sync_seq>$2 ORDER BY sync_seq LIMIT $3`, deviceID, sinceSeq, limit)
	if err != nil {
		return nil, fmt.Errorf("list device events: %w", err)
	}
	defer rows.Close()
	items := make([]domain.SyncEvent, 0)
	for rows.Next() {
		var item domain.SyncEvent
		var payload []byte
		if err := rows.Scan(&item.DeviceID, &item.SyncSeq, &item.EventType, &payload, &item.CreatedAt); err != nil {
			return nil, err
		}
		item.Payload = json.RawMessage(payload)
		items = append(items, item)
	}
	return items, rows.Err()
}
