package postgresstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"amini/internal/domain"

	"github.com/jackc/pgx/v5"
)

const sessionColumns = `id, user_id, device_id, created_at, last_seen_at, idle_expires_at, absolute_expires_at, revoked_at, revoke_reason, ip, user_agent`

func scanSession(scanner rowScanner) (domain.AuthSession, error) {
	var session domain.AuthSession
	err := scanner.Scan(
		&session.ID,
		&session.UserID,
		&session.DeviceID,
		&session.CreatedAt,
		&session.LastSeenAt,
		&session.IdleExpiresAt,
		&session.AbsoluteExpiresAt,
		&session.RevokedAt,
		&session.RevokeReason,
		&session.IP,
		&session.UserAgent,
	)
	return session, err
}

func insertSessionAndRefreshTx(ctx context.Context, tx pgx.Tx, session domain.NewSessionRecord, refreshToken domain.NewRefreshTokenRecord) (domain.AuthSession, error) {
	authSession, err := scanSession(tx.QueryRow(ctx, `
		INSERT INTO auth_sessions (id, user_id, device_id, created_at, last_seen_at, idle_expires_at, absolute_expires_at, ip, user_agent)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING `+sessionColumns,
		session.ID,
		session.UserID,
		session.DeviceID,
		session.CreatedAt,
		session.LastSeenAt,
		session.IdleExpiresAt,
		session.AbsoluteExpiresAt,
		session.IP,
		session.UserAgent,
	))
	if err != nil {
		return domain.AuthSession{}, fmt.Errorf("create auth session: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO refresh_tokens (id, session_id, token_hash, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5)
	`, refreshToken.ID, refreshToken.SessionID, refreshToken.TokenHash, refreshToken.CreatedAt, refreshToken.ExpiresAt); err != nil {
		return domain.AuthSession{}, fmt.Errorf("create refresh token: %w", err)
	}
	return authSession, nil
}

func (s *Store) GetAuthContext(ctx context.Context, sessionID string) (domain.AuthContext, error) {
	var authContext domain.AuthContext
	var userStatus, userRole string
	err := s.pool.QueryRow(ctx, `
		SELECT
			u.id, u.username, u.username_normalized, u.status, u.role, u.consent_policy_version, u.consent_at, u.created_at, u.updated_at,
			d.id, d.user_id, d.name, d.public_key, d.key_algorithm, d.key_fingerprint, d.created_at, d.updated_at, d.last_seen_at, d.revoked_at,
			s.id, s.user_id, s.device_id, s.created_at, s.last_seen_at, s.idle_expires_at, s.absolute_expires_at, s.revoked_at, s.revoke_reason, s.ip, s.user_agent
		FROM auth_sessions s
		JOIN users u ON u.id = s.user_id
		JOIN devices d ON d.id = s.device_id
		WHERE s.id = $1
	`, sessionID).Scan(
		&authContext.User.ID,
		&authContext.User.Username,
		&authContext.User.UsernameNormalized,
		&userStatus,
		&userRole,
		&authContext.User.ConsentPolicyVersion,
		&authContext.User.ConsentAt,
		&authContext.User.CreatedAt,
		&authContext.User.UpdatedAt,
		&authContext.Device.ID,
		&authContext.Device.UserID,
		&authContext.Device.Name,
		&authContext.Device.PublicKey,
		&authContext.Device.KeyAlgorithm,
		&authContext.Device.KeyFingerprint,
		&authContext.Device.CreatedAt,
		&authContext.Device.UpdatedAt,
		&authContext.Device.LastSeenAt,
		&authContext.Device.RevokedAt,
		&authContext.Session.ID,
		&authContext.Session.UserID,
		&authContext.Session.DeviceID,
		&authContext.Session.CreatedAt,
		&authContext.Session.LastSeenAt,
		&authContext.Session.IdleExpiresAt,
		&authContext.Session.AbsoluteExpiresAt,
		&authContext.Session.RevokedAt,
		&authContext.Session.RevokeReason,
		&authContext.Session.IP,
		&authContext.Session.UserAgent,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AuthContext{}, domain.ErrSessionNotFound
		}
		return domain.AuthContext{}, fmt.Errorf("get auth context: %w", err)
	}
	authContext.User.Status = domain.UserStatus(userStatus)
	authContext.User.Role = domain.UserRole(userRole)
	return authContext, nil
}

func (s *Store) TouchSession(ctx context.Context, sessionID string, seenAt, idleExpiresAt time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE auth_sessions
		SET last_seen_at = $2,
		    idle_expires_at = $3
		WHERE id = $1
		  AND revoked_at IS NULL
		  AND absolute_expires_at > $2
	`, sessionID, seenAt, idleExpiresAt)
	if err != nil {
		return fmt.Errorf("touch auth session: %w", err)
	}
	return nil
}

func (s *Store) RotateRefreshToken(ctx context.Context, input domain.RotateRefreshTokenInput) (domain.AuthContext, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.AuthContext{}, fmt.Errorf("begin refresh rotation transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var refreshTokenID, sessionID, userID, deviceID string
	var refreshExpiresAt, idleExpiresAt, absoluteExpiresAt time.Time
	var refreshUsedAt, refreshRevokedAt, sessionRevokedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT rt.id, rt.session_id, rt.expires_at, rt.used_at, rt.revoked_at,
		       s.user_id, s.device_id, s.idle_expires_at, s.absolute_expires_at, s.revoked_at
		FROM refresh_tokens rt
		JOIN auth_sessions s ON s.id = rt.session_id
		WHERE rt.token_hash = $1
		FOR UPDATE OF rt, s
	`, input.PresentedTokenHash).Scan(
		&refreshTokenID,
		&sessionID,
		&refreshExpiresAt,
		&refreshUsedAt,
		&refreshRevokedAt,
		&userID,
		&deviceID,
		&idleExpiresAt,
		&absoluteExpiresAt,
		&sessionRevokedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AuthContext{}, domain.ErrInvalidToken
		}
		return domain.AuthContext{}, fmt.Errorf("load refresh token for rotation: %w", err)
	}

	if refreshUsedAt != nil {
		if err := revokeSessionTx(ctx, tx, sessionID, "refresh_token_reused", input.Now); err != nil {
			return domain.AuthContext{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return domain.AuthContext{}, fmt.Errorf("commit refresh reuse revocation: %w", err)
		}
		return domain.AuthContext{}, &domain.RefreshTokenReuseError{UserID: userID, DeviceID: deviceID, SessionID: sessionID}
	}
	if refreshRevokedAt != nil || sessionRevokedAt != nil {
		return domain.AuthContext{}, domain.ErrInvalidToken
	}
	if !input.Now.Before(refreshExpiresAt) || !input.Now.Before(idleExpiresAt) || !input.Now.Before(absoluteExpiresAt) {
		return domain.AuthContext{}, domain.ErrTokenExpired
	}

	newIdleExpiresAt := input.SessionIdleExpiresAt
	if newIdleExpiresAt.After(absoluteExpiresAt) {
		newIdleExpiresAt = absoluteExpiresAt
	}
	newTokenExpiresAt := input.NewToken.ExpiresAt
	if newTokenExpiresAt.After(absoluteExpiresAt) {
		newTokenExpiresAt = absoluteExpiresAt
	}

	if _, err := tx.Exec(ctx, `
		UPDATE refresh_tokens
		SET used_at = $2,
		    replaced_by_token_id = $3
		WHERE id = $1
	`, refreshTokenID, input.Now, input.NewToken.ID); err != nil {
		return domain.AuthContext{}, fmt.Errorf("mark refresh token used: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO refresh_tokens (id, session_id, token_hash, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5)
	`, input.NewToken.ID, sessionID, input.NewToken.TokenHash, input.NewToken.CreatedAt, newTokenExpiresAt); err != nil {
		return domain.AuthContext{}, fmt.Errorf("insert rotated refresh token: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE auth_sessions
		SET last_seen_at = $2,
		    idle_expires_at = $3
		WHERE id = $1
	`, sessionID, input.SessionLastSeenAt, newIdleExpiresAt); err != nil {
		return domain.AuthContext{}, fmt.Errorf("update session during refresh rotation: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.AuthContext{}, fmt.Errorf("commit refresh rotation: %w", err)
	}
	return s.GetAuthContext(ctx, sessionID)
}

func (s *Store) RevokeSession(ctx context.Context, sessionID, reason string, revokedAt time.Time) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin revoke session transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	commandTag, err := tx.Exec(ctx, `
		UPDATE auth_sessions
		SET revoked_at = COALESCE(revoked_at, $2),
		    revoke_reason = COALESCE(revoke_reason, $3)
		WHERE id = $1
	`, sessionID, revokedAt, reason)
	if err != nil {
		return fmt.Errorf("revoke auth session: %w", err)
	}
	if commandTag.RowsAffected() == 0 {
		return domain.ErrSessionNotFound
	}
	if _, err := tx.Exec(ctx, `
		UPDATE refresh_tokens
		SET revoked_at = COALESCE(revoked_at, $2)
		WHERE session_id = $1
	`, sessionID, revokedAt); err != nil {
		return fmt.Errorf("revoke session refresh tokens: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit revoke session: %w", err)
	}
	return nil
}

func (s *Store) RevokeAllUserSessions(ctx context.Context, userID, reason string, revokedAt time.Time) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin revoke user sessions transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := revokeSessionsForUserTx(ctx, tx, userID, reason, revokedAt); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit revoke user sessions: %w", err)
	}
	return nil
}

func revokeSessionsForUserTx(ctx context.Context, tx pgx.Tx, userID, reason string, revokedAt time.Time) error {
	if _, err := tx.Exec(ctx, `
		UPDATE auth_sessions
		SET revoked_at = COALESCE(revoked_at, $2),
		    revoke_reason = COALESCE(revoke_reason, $3)
		WHERE user_id = $1 AND revoked_at IS NULL
	`, userID, revokedAt, reason); err != nil {
		return fmt.Errorf("revoke user sessions: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE refresh_tokens rt
		SET revoked_at = COALESCE(rt.revoked_at, $2)
		FROM auth_sessions s
		WHERE rt.session_id = s.id
		  AND s.user_id = $1
		  AND rt.revoked_at IS NULL
	`, userID, revokedAt); err != nil {
		return fmt.Errorf("revoke user refresh tokens: %w", err)
	}
	return nil
}

func revokeSessionTx(ctx context.Context, tx pgx.Tx, sessionID, reason string, revokedAt time.Time) error {
	if _, err := tx.Exec(ctx, `
		UPDATE auth_sessions
		SET revoked_at = COALESCE(revoked_at, $2),
		    revoke_reason = COALESCE(revoke_reason, $3)
		WHERE id = $1
	`, sessionID, revokedAt, reason); err != nil {
		return fmt.Errorf("revoke session in transaction: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE refresh_tokens
		SET revoked_at = COALESCE(revoked_at, $2)
		WHERE session_id = $1
	`, sessionID, revokedAt); err != nil {
		return fmt.Errorf("revoke refresh tokens in transaction: %w", err)
	}
	return nil
}

func revokeSessionsForDeviceTx(ctx context.Context, tx pgx.Tx, deviceID, reason string, revokedAt time.Time) error {
	if _, err := tx.Exec(ctx, `
		UPDATE auth_sessions
		SET revoked_at = COALESCE(revoked_at, $2),
		    revoke_reason = COALESCE(revoke_reason, $3)
		WHERE device_id = $1 AND revoked_at IS NULL
	`, deviceID, revokedAt, reason); err != nil {
		return fmt.Errorf("revoke device sessions: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE refresh_tokens rt
		SET revoked_at = COALESCE(rt.revoked_at, $2)
		FROM auth_sessions s
		WHERE rt.session_id = s.id
		  AND s.device_id = $1
		  AND rt.revoked_at IS NULL
	`, deviceID, revokedAt); err != nil {
		return fmt.Errorf("revoke device refresh tokens: %w", err)
	}
	return nil
}
