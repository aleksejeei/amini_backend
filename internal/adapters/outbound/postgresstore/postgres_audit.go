package postgresstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"amini/internal/domain"

	"github.com/jackc/pgx/v5"
)

const auditLockKey int64 = 73040522

func (s *Store) AppendAuditEvent(ctx context.Context, input domain.AuditEventInput) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin audit transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, auditLockKey); err != nil {
		return fmt.Errorf("acquire audit lock: %w", err)
	}

	var sequence int64
	previousHash := strings.Repeat("0", 64)
	var lastSequence int64
	var lastHash string
	err = tx.QueryRow(ctx, `SELECT entry_sequence, entry_hash FROM audit_log ORDER BY entry_sequence DESC LIMIT 1`).Scan(&lastSequence, &lastHash)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("load audit chain head: %w", err)
	}
	if err == nil {
		sequence = lastSequence + 1
		previousHash = lastHash
	} else {
		sequence = 1
	}

	occurredAt := input.OccurredAt.UTC()
	if occurredAt.IsZero() {
		occurredAt = time.Now().UTC()
	}
	occurredAt = occurredAt.Round(time.Microsecond)
	metadata := input.Metadata
	if metadata == nil {
		metadata = map[string]any{}
	}
	metadataBytes, err := json.Marshal(metadata)
	if err != nil {
		return fmt.Errorf("marshal audit metadata: %w", err)
	}

	var storedMetadata string
	if err := tx.QueryRow(ctx, `SELECT $1::jsonb::text`, string(metadataBytes)).Scan(&storedMetadata); err != nil {
		return fmt.Errorf("canonicalize audit metadata: %w", err)
	}
	metadataBytes = []byte(storedMetadata)

	entryHash := computeAuditEntryHash(previousHash, sequence, occurredAt, input, metadataBytes)
	_, err = tx.Exec(ctx, `
		INSERT INTO audit_log (
			entry_sequence, occurred_at, actor_user_id, actor_device_id, event_type,
			object_type, object_id, result, source_ip, user_agent, request_id,
			metadata, previous_hash, entry_hash
		)
		VALUES ($1, $2, $3::uuid, $4::uuid, $5, $6, $7, $8, $9, $10, $11, $12::jsonb, $13, $14)
	`,
		sequence,
		occurredAt,
		input.ActorUserID,
		input.ActorDeviceID,
		input.EventType,
		nilIfEmpty(input.ObjectType),
		nilIfEmpty(input.ObjectID),
		input.Result,
		nilIfEmpty(input.SourceIP),
		nilIfEmpty(input.UserAgent),
		nilIfEmpty(input.RequestID),
		string(metadataBytes),
		previousHash,
		entryHash,
	)
	if err != nil {
		return fmt.Errorf("append audit event: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit audit event: %w", err)
	}
	return nil
}

func computeAuditEntryHash(previousHash string, sequence int64, occurredAt time.Time, input domain.AuditEventInput, metadataBytes []byte) string {
	canonical, _ := json.Marshal([]any{
		previousHash,
		sequence,
		occurredAt.UTC().Format(time.RFC3339Nano),
		stringValue(input.ActorUserID),
		stringValue(input.ActorDeviceID),
		input.EventType,
		input.ObjectType,
		input.ObjectID,
		input.Result,
		input.SourceIP,
		input.UserAgent,
		input.RequestID,
		string(metadataBytes),
	})
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func nilIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}
