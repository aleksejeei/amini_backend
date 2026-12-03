package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"amini/internal/domain"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var defaultEncryption = json.RawMessage(`{"algorithm":"none"}`)

const messageColumns = `id, chat_id, sender_id, client_message_id, seq, content_type, payload, encryption::text, created_at`

func scanMessage(scanner rowScanner) (domain.Message, error) {
	var message domain.Message
	var encryptionText string
	err := scanner.Scan(
		&message.ID,
		&message.ChatID,
		&message.SenderID,
		&message.ClientMessageID,
		&message.Seq,
		&message.ContentType,
		&message.Payload,
		&encryptionText,
		&message.CreatedAt,
	)
	if encryptionText == "" {
		message.Encryption = defaultEncryption
	} else {
		message.Encryption = json.RawMessage(encryptionText)
	}
	message.KeyEnvelopes = make([]domain.MessageKeyEnvelope, 0)
	message.Receipts = make([]domain.MessageReceipt, 0)
	return message, err
}

func (s *PostgresStore) CreateMessage(ctx context.Context, input CreateMessageInput) (domain.Message, bool, error) {
	if input.ClientMessageID != nil {
		message, err := s.getMessageByClientID(ctx, input.ChatID, input.SenderID, *input.ClientMessageID)
		if err == nil {
			return message, false, nil
		}
		if !errors.Is(err, ErrMessageNotFound) {
			return domain.Message{}, false, err
		}
	}

	if input.Encryption == nil || len(input.Encryption) == 0 {
		input.Encryption = defaultEncryption
	}
	if input.ContentType == "" {
		input.ContentType = "text"
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Message{}, false, fmt.Errorf("begin create message: %w", err)
	}
	defer tx.Rollback(ctx)

	var chatExists, isMember bool
	if err := tx.QueryRow(ctx, `
		SELECT
			EXISTS(SELECT 1 FROM chats WHERE id=$1),
			EXISTS(SELECT 1 FROM chat_members WHERE chat_id=$1 AND user_id=$2)
	`, input.ChatID, input.SenderID).Scan(&chatExists, &isMember); err != nil {
		return domain.Message{}, false, fmt.Errorf("check message sender membership: %w", err)
	}
	if !chatExists {
		return domain.Message{}, false, ErrChatNotFound
	}
	if !isMember {
		return domain.Message{}, false, ErrNotChatMember
	}

	var seq int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO chat_counters (chat_id, last_seq)
		VALUES ($1, 1)
		ON CONFLICT (chat_id) DO UPDATE
		SET last_seq = chat_counters.last_seq + 1
		RETURNING last_seq
	`, input.ChatID).Scan(&seq); err != nil {
		return domain.Message{}, false, fmt.Errorf("allocate chat message sequence: %w", err)
	}

	messageID := uuid.NewString()
	err = tx.QueryRow(ctx, `
		INSERT INTO messages (id, chat_id, sender_id, client_message_id, seq, content_type, payload, encryption)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb)
		RETURNING seq
	`, messageID, input.ChatID, input.SenderID, input.ClientMessageID, seq, input.ContentType, input.Payload, string(input.Encryption)).Scan(&seq)
	if err != nil {
		if isUniqueViolation(err) && input.ClientMessageID != nil {
			_ = tx.Rollback(ctx)
			message, getErr := s.getMessageByClientID(ctx, input.ChatID, input.SenderID, *input.ClientMessageID)
			if getErr != nil {
				return domain.Message{}, false, getErr
			}
			return message, false, nil
		}
		return domain.Message{}, false, fmt.Errorf("insert message: %w", err)
	}

	recipientRows, err := tx.Query(ctx, `
		SELECT user_id
		FROM chat_members
		WHERE chat_id = $1 AND user_id <> $2
	`, input.ChatID, input.SenderID)
	if err != nil {
		return domain.Message{}, false, fmt.Errorf("list message recipients: %w", err)
	}
	recipientIDs := make([]string, 0)
	for recipientRows.Next() {
		var recipientID string
		if err := recipientRows.Scan(&recipientID); err != nil {
			recipientRows.Close()
			return domain.Message{}, false, fmt.Errorf("scan message recipient: %w", err)
		}
		recipientIDs = append(recipientIDs, recipientID)
	}
	if err := recipientRows.Err(); err != nil {
		recipientRows.Close()
		return domain.Message{}, false, fmt.Errorf("iterate message recipients: %w", err)
	}
	recipientRows.Close()

	for _, recipientID := range recipientIDs {
		if _, err := tx.Exec(ctx, `
			INSERT INTO message_recipients (message_id, user_id, status)
			VALUES ($1, $2, 'sent')
		`, messageID, recipientID); err != nil {
			return domain.Message{}, false, fmt.Errorf("insert message recipient: %w", err)
		}
	}

	for _, envelope := range input.KeyEnvelopes {
		if _, err := tx.Exec(ctx, `
			INSERT INTO message_key_envelopes (message_id, user_id, encrypted_key, algorithm)
			VALUES ($1, $2, $3, $4)
		`, messageID, envelope.UserID, envelope.EncryptedKey, envelope.Algorithm); err != nil {
			return domain.Message{}, false, fmt.Errorf("insert message key envelope: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.Message{}, false, fmt.Errorf("commit create message: %w", err)
	}

	message, err := s.GetMessage(ctx, messageID)
	if err != nil {
		return domain.Message{}, false, err
	}
	return message, true, nil
}

func (s *PostgresStore) GetMessage(ctx context.Context, messageID string) (domain.Message, error) {
	message, err := scanMessage(s.pool.QueryRow(ctx, `
		SELECT `+messageColumns+`
		FROM messages
		WHERE id = $1
	`, messageID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Message{}, ErrMessageNotFound
		}
		return domain.Message{}, fmt.Errorf("get message: %w", err)
	}
	messages := []domain.Message{message}
	if err := s.attachMessageDetails(ctx, messages); err != nil {
		return domain.Message{}, err
	}
	return messages[0], nil
}

func (s *PostgresStore) ListMessagesAfter(ctx context.Context, chatID, userID string, afterSeq int64, limit int) ([]domain.Message, error) {
	if err := s.requireChatMember(ctx, chatID, userID); err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
		SELECT `+messageColumns+`
		FROM messages
		WHERE chat_id = $1
		  AND seq > $2
		  AND deleted_at IS NULL
		ORDER BY seq ASC
		LIMIT $3
	`, chatID, afterSeq, limit)
	if err != nil {
		return nil, fmt.Errorf("list messages after seq: %w", err)
	}

	messages, err := s.scanMessages(rows)
	if err != nil {
		return nil, err
	}
	if err := s.attachMessageDetails(ctx, messages); err != nil {
		return nil, err
	}
	return messages, nil
}

func (s *PostgresStore) ListMessagesBefore(ctx context.Context, chatID, userID string, beforeSeq int64, limit int) ([]domain.Message, error) {
	if err := s.requireChatMember(ctx, chatID, userID); err != nil {
		return nil, err
	}

	var rows pgx.Rows
	var err error
	if beforeSeq > 0 {
		rows, err = s.pool.Query(ctx, `
			SELECT `+messageColumns+`
			FROM messages
			WHERE chat_id = $1
			  AND seq < $2
			  AND deleted_at IS NULL
			ORDER BY seq DESC
			LIMIT $3
		`, chatID, beforeSeq, limit)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT `+messageColumns+`
			FROM messages
			WHERE chat_id = $1
			  AND deleted_at IS NULL
			ORDER BY seq DESC
			LIMIT $2
		`, chatID, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("list messages before seq: %w", err)
	}

	messages, err := s.scanMessages(rows)
	if err != nil {
		return nil, err
	}
	for left, right := 0, len(messages)-1; left < right; left, right = left+1, right-1 {
		messages[left], messages[right] = messages[right], messages[left]
	}
	if err := s.attachMessageDetails(ctx, messages); err != nil {
		return nil, err
	}
	return messages, nil
}

func (s *PostgresStore) ListMessagesPendingDelivery(ctx context.Context, userID string, limit int) ([]domain.Message, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.`+messageColumns+`
		FROM messages m
		JOIN message_recipients r ON r.message_id = m.id
		WHERE r.user_id = $1
		  AND r.status = 'sent'
		  AND m.deleted_at IS NULL
		ORDER BY m.seq ASC
		LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, fmt.Errorf("list messages pending delivery: %w", err)
	}
	messages, err := s.scanMessages(rows)
	if err != nil {
		return nil, err
	}
	if err := s.attachMessageDetails(ctx, messages); err != nil {
		return nil, err
	}
	return messages, nil
}

func (s *PostgresStore) LatestSeq(ctx context.Context, chatID string) (int64, error) {
	var seq int64
	if err := s.pool.QueryRow(ctx, `
		SELECT COALESCE(MAX(seq), 0)
		FROM messages
		WHERE chat_id = $1
	`, chatID).Scan(&seq); err != nil {
		return 0, fmt.Errorf("get latest message seq: %w", err)
	}
	return seq, nil
}

func (s *PostgresStore) UpsertReceipt(ctx context.Context, messageID, userID, status string) (domain.MessageReceipt, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.MessageReceipt{}, fmt.Errorf("begin upsert receipt: %w", err)
	}
	defer tx.Rollback(ctx)

	var receipt domain.MessageReceipt
	err = tx.QueryRow(ctx, `
		UPDATE message_recipients r
		SET status = CASE
				WHEN r.status = 'read' AND $3 <> 'read' THEN r.status
				ELSE $3
			END,
			delivered_at = CASE
				WHEN $3 IN ('delivered', 'read') AND r.delivered_at IS NULL THEN now()
				ELSE r.delivered_at
			END,
			read_at = CASE
				WHEN $3 = 'read' AND r.read_at IS NULL THEN now()
				ELSE r.read_at
			END,
			updated_at = CASE
				WHEN r.status = 'read' AND $3 <> 'read' THEN r.updated_at
				ELSE now()
			END
		WHERE r.message_id = $1 AND r.user_id = $2
		RETURNING r.message_id, r.user_id, r.status, r.delivered_at, r.read_at, r.updated_at
	`, messageID, userID, status).Scan(
		&receipt.MessageID,
		&receipt.UserID,
		&receipt.Status,
		&receipt.DeliveredAt,
		&receipt.ReadAt,
		&receipt.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.MessageReceipt{}, ErrReceiptNotFound
		}
		return domain.MessageReceipt{}, fmt.Errorf("upsert message receipt: %w", err)
	}

	if receipt.Status == domain.MessageStatusRead {
		if _, err := tx.Exec(ctx, `
			UPDATE message_recipients r
			SET status = 'read',
			    delivered_at = COALESCE(r.delivered_at, now()),
			    read_at = COALESCE(r.read_at, now()),
			    updated_at = now()
			FROM messages target, messages previous
			WHERE target.id = $1
			  AND previous.chat_id = target.chat_id
			  AND previous.seq <= target.seq
			  AND r.message_id = previous.id
			  AND r.user_id = $2
			  AND r.status <> 'read'
		`, messageID, userID); err != nil {
			return domain.MessageReceipt{}, fmt.Errorf("mark previous messages read: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE chat_members
			SET last_read_seq = GREATEST(last_read_seq, (
				SELECT seq FROM messages WHERE id = $1
			))
			WHERE chat_id = (SELECT chat_id FROM messages WHERE id = $1)
			  AND user_id = $2
		`, messageID, userID); err != nil {
			return domain.MessageReceipt{}, fmt.Errorf("update last read seq: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.MessageReceipt{}, fmt.Errorf("commit upsert receipt: %w", err)
	}
	return receipt, nil
}

func (s *PostgresStore) requireChatMember(ctx context.Context, chatID, userID string) error {
	var chatExists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM chats WHERE id=$1)`, chatID).Scan(&chatExists); err != nil {
		return fmt.Errorf("check chat existence: %w", err)
	}
	if !chatExists {
		return ErrChatNotFound
	}
	member, err := s.IsChatMember(ctx, chatID, userID)
	if err != nil {
		return err
	}
	if !member {
		return ErrNotChatMember
	}
	return nil
}

func (s *PostgresStore) scanMessages(rows pgx.Rows) ([]domain.Message, error) {
	defer rows.Close()
	messages := make([]domain.Message, 0)
	for rows.Next() {
		message, err := scanMessage(rows)
		if err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate messages: %w", err)
	}
	return messages, nil
}

func (s *PostgresStore) attachMessageDetails(ctx context.Context, messages []domain.Message) error {
	if len(messages) == 0 {
		return nil
	}

	ids := make([]string, 0, len(messages))
	positions := make(map[string]int, len(messages))
	for i := range messages {
		ids = append(ids, messages[i].ID)
		positions[messages[i].ID] = i
	}

	receiptRows, err := s.pool.Query(ctx, `
		SELECT message_id, user_id, status, delivered_at, read_at, updated_at
		FROM message_recipients
		WHERE message_id = ANY($1)
		ORDER BY user_id
	`, ids)
	if err != nil {
		return fmt.Errorf("list message receipts: %w", err)
	}
	for receiptRows.Next() {
		var receipt domain.MessageReceipt
		if err := receiptRows.Scan(
			&receipt.MessageID,
			&receipt.UserID,
			&receipt.Status,
			&receipt.DeliveredAt,
			&receipt.ReadAt,
			&receipt.UpdatedAt,
		); err != nil {
			receiptRows.Close()
			return fmt.Errorf("scan message receipt: %w", err)
		}
		if pos, ok := positions[receipt.MessageID]; ok {
			messages[pos].Receipts = append(messages[pos].Receipts, receipt)
		}
	}
	if err := receiptRows.Err(); err != nil {
		receiptRows.Close()
		return fmt.Errorf("iterate message receipts: %w", err)
	}
	receiptRows.Close()

	envelopeRows, err := s.pool.Query(ctx, `
		SELECT message_id, user_id, encrypted_key, algorithm
		FROM message_key_envelopes
		WHERE message_id = ANY($1)
		ORDER BY user_id
	`, ids)
	if err != nil {
		return fmt.Errorf("list message key envelopes: %w", err)
	}
	for envelopeRows.Next() {
		var envelope domain.MessageKeyEnvelope
		if err := envelopeRows.Scan(
			&envelope.MessageID,
			&envelope.UserID,
			&envelope.EncryptedKey,
			&envelope.Algorithm,
		); err != nil {
			envelopeRows.Close()
			return fmt.Errorf("scan message key envelope: %w", err)
		}
		if pos, ok := positions[envelope.MessageID]; ok {
			messages[pos].KeyEnvelopes = append(messages[pos].KeyEnvelopes, envelope)
		}
	}
	if err := envelopeRows.Err(); err != nil {
		envelopeRows.Close()
		return fmt.Errorf("iterate message key envelopes: %w", err)
	}
	envelopeRows.Close()

	return nil
}

func (s *PostgresStore) getMessageByClientID(ctx context.Context, chatID, senderID, clientMessageID string) (domain.Message, error) {
	message, err := scanMessage(s.pool.QueryRow(ctx, `
		SELECT `+messageColumns+`
		FROM messages
		WHERE chat_id = $1
		  AND sender_id = $2
		  AND client_message_id = $3
	`, chatID, senderID, clientMessageID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Message{}, ErrMessageNotFound
		}
		return domain.Message{}, fmt.Errorf("get message by client id: %w", err)
	}
	messages := []domain.Message{message}
	if err := s.attachMessageDetails(ctx, messages); err != nil {
		return domain.Message{}, err
	}
	return messages[0], nil
}

func (s *PostgresStore) getLastMessage(ctx context.Context, chatID string) (*domain.Message, error) {
	message, err := scanMessage(s.pool.QueryRow(ctx, `
		SELECT `+messageColumns+`
		FROM messages
		WHERE chat_id = $1
		  AND deleted_at IS NULL
		ORDER BY seq DESC
		LIMIT 1
	`, chatID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get last message: %w", err)
	}
	messages := []domain.Message{message}
	if err := s.attachMessageDetails(ctx, messages); err != nil {
		return nil, err
	}
	return &messages[0], nil
}
