package postgresstore

import (
	"context"
	"fmt"
	"time"

	"amini/internal/domain"
)

func (s *Store) CleanupRetention(ctx context.Context, cfg domain.RetentionConfig, now time.Time) error {
	if cfg.MessageTTL > 0 {
		if _, err := s.pool.Exec(ctx, `DELETE FROM messages WHERE created_at<$1`, now.Add(-cfg.MessageTTL)); err != nil {
			return fmt.Errorf("cleanup messages: %w", err)
		}
	}
	if cfg.DeviceEventTTL > 0 {
		if _, err := s.pool.Exec(ctx, `DELETE FROM device_events WHERE created_at<$1`, now.Add(-cfg.DeviceEventTTL)); err != nil {
			return fmt.Errorf("cleanup device events: %w", err)
		}
	}
	if cfg.SessionGraceTTL > 0 {
		cutoff := now.Add(-cfg.SessionGraceTTL)
		if _, err := s.pool.Exec(ctx, `DELETE FROM refresh_tokens WHERE expires_at<$1`, cutoff); err != nil {
			return fmt.Errorf("cleanup refresh tokens: %w", err)
		}
		if _, err := s.pool.Exec(ctx, `DELETE FROM auth_sessions WHERE absolute_expires_at<$1`, cutoff); err != nil {
			return fmt.Errorf("cleanup sessions: %w", err)
		}
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM message_keys WHERE user_id IN (SELECT user_id FROM deletion_requests WHERE status='pending' AND purge_after<=$1)`, now); err != nil {
		return fmt.Errorf("purge deleted user keys: %w", err)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM key_backups WHERE user_id IN (SELECT user_id FROM deletion_requests WHERE status='pending' AND purge_after<=$1)`, now); err != nil {
		return fmt.Errorf("purge deleted user key backups: %w", err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE devices SET pubkey=NULL, fingerprint=NULL, updated_at=now() WHERE user_id IN (SELECT user_id FROM deletion_requests WHERE status='pending' AND purge_after<=$1)`, now); err != nil {
		return fmt.Errorf("purge deleted user device keys: %w", err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE deletion_requests SET status='completed',completed_at=$1 WHERE status='pending' AND purge_after<=$1`, now); err != nil {
		return fmt.Errorf("complete deletion requests: %w", err)
	}
	return nil
}
