package postgresstore

import (
	"context"
	"errors"
	"fmt"

	"amini/internal/domain"

	"github.com/jackc/pgx/v5"
)

// Keep backup deletion and target rotation outside a recovery operation.
// A revoked source can still have a backup, but cannot act as the target.
func lockRecoveryScope(ctx context.Context, tx pgx.Tx, scope domain.RecoveryScope, write bool) error {
	lock := " FOR SHARE"
	if write {
		// Serialize retries for the same target before checking existing envelopes.
		lock = " FOR NO KEY UPDATE"
	}
	var fingerprint string
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(fingerprint,'') FROM devices
		WHERE id=$1::uuid AND user_id=$2::uuid AND revoked_at IS NULL`+lock,
		scope.TargetDeviceID, scope.UserID).Scan(&fingerprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrAccessDenied
	}
	if err != nil {
		return fmt.Errorf("lock recovery target: %w", err)
	}
	if fingerprint == "" || fingerprint != scope.TargetFingerprint {
		return domain.ErrKeyMismatch
	}
	var ok bool
	err = tx.QueryRow(ctx, `
		SELECT true FROM key_backups b JOIN devices d ON d.id=b.device_id AND d.user_id=b.user_id
		WHERE b.device_id=$1::uuid AND b.user_id=$2::uuid AND d.id<>$3::uuid FOR SHARE OF b`,
		scope.SourceDeviceID, scope.UserID, scope.TargetDeviceID).Scan(&ok)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrKeyBackupNotFound
	}
	if err != nil {
		return fmt.Errorf("lock recovery backup: %w", err)
	}
	return nil
}

const recoveryFrom = `
	FROM messages m
	JOIN chat_members cm ON cm.chat_id=m.chat_id AND cm.user_id=$1::uuid
		AND cm.left_at IS NULL AND m.seq>=cm.visible_from_seq
	JOIN message_keys src ON src.message_id=m.id AND src.device_id=$2::uuid AND src.user_id=cm.user_id
	LEFT JOIN message_keys dst ON dst.message_id=m.id AND dst.device_id=$3::uuid`

func (s *Store) ListRecoveryMessages(ctx context.Context, scope domain.RecoveryScope, after int64, limit int) ([]domain.RecoveryMessage, error) {
	var items []domain.RecoveryMessage
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockRecoveryScope(ctx, tx, scope, false); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT m.id::text,m.chat_id,m.sender_device_id::text,m.client_msg_id::text,
				m.type,m.data,m.iv,src.key,m.seq`+recoveryFrom+`
			WHERE m.seq>$4 AND dst.message_id IS NULL ORDER BY m.seq LIMIT $5`,
			scope.UserID, scope.SourceDeviceID, scope.TargetDeviceID, after, limit)
		if err != nil {
			return fmt.Errorf("list recovery messages: %w", err)
		}
		items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[domain.RecoveryMessage])
		return err
	})
	return items, err
}

func (s *Store) RestoreMessageKeys(ctx context.Context, scope domain.RecoveryScope, keys []domain.RestoredKey) error {
	ids, envelopes := make([]string, len(keys)), make([]string, len(keys))
	for i, k := range keys {
		ids[i], envelopes[i] = k.MessageID, k.Key
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Match the send path's lock order: membership before devices.
		if _, err := tx.Exec(ctx, `
			SELECT cm.chat_id FROM chat_members cm
			JOIN messages m ON m.chat_id=cm.chat_id
			WHERE cm.user_id=$1::uuid AND m.id=ANY($2::uuid[])
			ORDER BY cm.chat_id FOR SHARE OF cm`, scope.UserID, ids); err != nil {
			return fmt.Errorf("lock recovery memberships: %w", err)
		}
		if err := lockRecoveryScope(ctx, tx, scope, true); err != nil {
			return err
		}
		var eligible, conflicts int
		err := tx.QueryRow(ctx, `
			WITH candidates AS (
				SELECT m.id, incoming.envelope, dst.key AS existing, dst.restored`+recoveryFrom+`
				JOIN unnest($4::text[], $5::text[]) AS incoming(id,envelope) ON m.id=incoming.id::uuid
				ORDER BY m.id FOR SHARE OF cm,src,m
			), added AS (
				INSERT INTO message_keys(message_id,device_id,user_id,key,algorithm,restored)
				SELECT id,$3::uuid,$1::uuid,envelope,'RSA-OAEP-SHA-256',true
				FROM candidates WHERE existing IS NULL
			)
			SELECT count(*), count(*) FILTER (WHERE existing IS NOT NULL AND
				(NOT restored OR existing<>envelope)) FROM candidates`,
			scope.UserID, scope.SourceDeviceID, scope.TargetDeviceID, ids, envelopes).Scan(&eligible, &conflicts)
		if err != nil {
			if isUniqueViolation(err) {
				return domain.ErrConflict
			}
			return fmt.Errorf("restore message envelopes: %w", err)
		}
		if eligible != len(keys) {
			return domain.ErrMessageNotFound
		}
		if conflicts != 0 {
			return domain.ErrConflict
		}
		return nil
	})
}
