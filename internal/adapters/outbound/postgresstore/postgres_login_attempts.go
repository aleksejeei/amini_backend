package postgresstore

import (
	"context"
	"fmt"
	"time"
)

func (s *Store) FailedLoginWindow(ctx context.Context, usernameNormalized, ip string, since time.Time) (int, time.Time, error) {
	var count int
	var latestFailure *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT count(*), max(created_at)
		FROM login_attempts
		WHERE username_normalized = $1
		  AND ip = $2
		  AND success = false
		  AND created_at >= $3
	`, usernameNormalized, ip, since).Scan(&count, &latestFailure)
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("count failed login attempts: %w", err)
	}
	if latestFailure == nil {
		return count, time.Time{}, nil
	}
	return count, *latestFailure, nil
}

func (s *Store) RecordLoginAttempt(ctx context.Context, usernameNormalized, ip string, success bool) error {
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO login_attempts (username_normalized, ip, success)
		VALUES ($1, $2, $3)
	`, usernameNormalized, ip, success); err != nil {
		return fmt.Errorf("record login attempt: %w", err)
	}
	return nil
}

func (s *Store) ClearLoginAttempts(ctx context.Context, usernameNormalized, ip string) error {
	if _, err := s.pool.Exec(ctx, `
		DELETE FROM login_attempts
		WHERE username_normalized = $1 AND ip = $2
	`, usernameNormalized, ip); err != nil {
		return fmt.Errorf("clear login attempts: %w", err)
	}
	return nil
}
