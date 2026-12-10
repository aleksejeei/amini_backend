package postgresstore

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"amini/internal/domain"

	"github.com/jackc/pgx/v5"
)

func (s *Store) GetLastSyncSeq(ctx context.Context, deviceID string) (int64, error) {
	var seq int64
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(max(seq), 0) FROM device_events WHERE device_id = $1::uuid`, deviceID).Scan(&seq); err != nil {
		return 0, fmt.Errorf("get device sync sequence: %w", err)
	}
	return seq, nil
}

var _ domain.SyncRepository = (*Store)(nil)

const globalSequenceLockKey int64 = 73040522

func lockGlobalSequenceTx(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, globalSequenceLockKey); err != nil {
		return fmt.Errorf("lock global sequence: %w", err)
	}
	return nil
}

func appendDeviceEventTx(ctx context.Context, tx pgx.Tx, deviceID, eventType string, payload json.RawMessage, at time.Time) (int64, error) {
	if err := lockGlobalSequenceTx(ctx, tx); err != nil {
		return 0, err
	}
	if payload == nil {
		payload = json.RawMessage(`{}`)
	}
	var seq int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO device_events(device_id,seq,event_type,payload,created_at)
		VALUES($1::uuid,nextval('app_seq'),$2,$3::jsonb,$4)
		RETURNING seq
	`, deviceID, eventType, string(payload), at).Scan(&seq); err != nil {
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
	rows, err := s.pool.Query(ctx, `
		SELECT device_id::text,seq,event_type,payload,created_at
		FROM device_events
		WHERE device_id=$1::uuid AND seq>$2
		ORDER BY seq
		LIMIT $3
	`, deviceID, sinceSeq, limit)
	if err != nil {
		return nil, fmt.Errorf("list device events: %w", err)
	}
	defer rows.Close()
	items := make([]domain.SyncEvent, 0)
	for rows.Next() {
		var item domain.SyncEvent
		var payload []byte
		if err := rows.Scan(&item.DeviceID, &item.Seq, &item.EventType, &payload, &item.CreatedAt); err != nil {
			return nil, err
		}
		item.Payload = json.RawMessage(payload)
		items = append(items, item)
	}
	return items, rows.Err()
}
