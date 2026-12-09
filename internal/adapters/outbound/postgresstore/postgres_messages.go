package postgresstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"amini/internal/domain"

	"github.com/jackc/pgx/v5"
)

func scanMessage(scanner rowScanner) (domain.Message, error) {
	var message domain.Message
	var mentions []byte
	err := scanner.Scan(
		&message.ID,
		&message.ChatID,
		&message.SenderID,
		&message.SenderDeviceID,
		&message.ClientMsgID,
		&message.ChatSeq,
		&message.Type,
		&message.Ciphertext,
		&message.IV,
		&mentions,
		&message.CreatedAt,
	)
	message.Mentions = json.RawMessage(mentions)
	return message, err
}

const messageColumns = `id, chat_id, sender_id, sender_device_id, client_msg_id, chat_seq, type, ciphertext, iv, mentions, created_at`

func (s *Store) SaveEncryptedMessage(ctx context.Context, input domain.NewMessageRecord, eventFactories ...domain.MessageEventFactory) (domain.StoredMessage, bool, error) {
	if existing, found, err := s.getMessageByClientID(ctx, input.SenderDeviceID, input.ClientMsgID); err != nil {
		return domain.StoredMessage{}, false, err
	} else if found {
		if sameEncryptedMessage(existing.Message, input) {
			return existing, true, nil
		}
		return domain.StoredMessage{}, false, domain.ErrConflict
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.StoredMessage{}, false, fmt.Errorf("begin save message transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var memberCount int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM chat_members
		WHERE chat_id = $1 AND user_id = $2 AND left_at IS NULL
	`, input.ChatID, input.SenderID).Scan(&memberCount); err != nil {
		return domain.StoredMessage{}, false, fmt.Errorf("check sender membership: %w", err)
	}
	if memberCount == 0 {
		return domain.StoredMessage{}, false, domain.ErrNotChatMember
	}

	var chatSeq int64
	if err := tx.QueryRow(ctx, `
		UPDATE chat_counters
		SET last_seq = last_seq + 1
		WHERE chat_id = $1
		RETURNING last_seq
	`, input.ChatID).Scan(&chatSeq); err != nil {
		return domain.StoredMessage{}, false, fmt.Errorf("allocate chat sequence: %w", err)
	}

	message, err := scanMessage(tx.QueryRow(ctx, `
		INSERT INTO messages (id, chat_id, sender_id, sender_device_id, client_msg_id, chat_seq, type, ciphertext, iv, mentions, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11)
		RETURNING `+messageColumns,
		input.ID, input.ChatID, input.SenderID, input.SenderDeviceID, input.ClientMsgID,
		chatSeq, input.Type, input.Ciphertext, input.IV, string(input.Mentions), input.CreatedAt,
	))
	if err != nil {
		if isUniqueViolation(err) {
			_ = tx.Rollback(ctx)
			if existing, found, lookupErr := s.getMessageByClientID(ctx, input.SenderDeviceID, input.ClientMsgID); lookupErr == nil && found && sameEncryptedMessage(existing.Message, input) {
				return existing, true, nil
			}
			return domain.StoredMessage{}, false, domain.ErrConflict
		}
		return domain.StoredMessage{}, false, fmt.Errorf("insert encrypted message: %w", err)
	}

	keys := make([]domain.MessageKey, 0, len(input.Keys))
	for _, key := range input.Keys {
		var userID string
		if err := tx.QueryRow(ctx, `SELECT user_id FROM devices WHERE id = $1 AND revoked_at IS NULL`, key.DeviceID).Scan(&userID); err != nil {
			return domain.StoredMessage{}, false, fmt.Errorf("resolve key device: %w", err)
		}
		var inserted domain.MessageKey
		if err := tx.QueryRow(ctx, `
			INSERT INTO message_keys (message_id, device_id, user_id, wrapped_key, algorithm, created_at)
			VALUES ($1,$2,$3,$4,$5,$6)
			RETURNING message_id, device_id, user_id, wrapped_key, algorithm, created_at
		`, message.ID, key.DeviceID, userID, key.WrappedKey, key.Algorithm, input.CreatedAt).Scan(
			&inserted.MessageID, &inserted.DeviceID, &inserted.UserID, &inserted.WrappedKey, &inserted.Algorithm, &inserted.CreatedAt,
		); err != nil {
			return domain.StoredMessage{}, false, fmt.Errorf("insert message key: %w", err)
		}
		keys = append(keys, inserted)
	}

	for _, participantID := range input.ParticipantIDs {
		if participantID == input.SenderID {
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO message_statuses (message_id, user_id, status, updated_at)
			VALUES ($1,$2,'sent',$3)
			ON CONFLICT (message_id, user_id) DO NOTHING
		`, message.ID, participantID, input.CreatedAt); err != nil {
			return domain.StoredMessage{}, false, fmt.Errorf("insert message status: %w", err)
		}
	}

	stored := domain.StoredMessage{Message: message, Keys: keys}
	for _, factory := range eventFactories {
		if factory == nil {
			continue
		}
		for _, event := range factory(stored) {
			if _, err := appendDeviceEventTx(ctx, tx, event.DeviceID, event.EventType, event.Payload, input.CreatedAt); err != nil {
				return domain.StoredMessage{}, false, fmt.Errorf("append transactional device event: %w", err)
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.StoredMessage{}, false, fmt.Errorf("commit encrypted message: %w", err)
	}
	return stored, false, nil
}

func sameEncryptedMessage(message domain.Message, input domain.NewMessageRecord) bool {
	return message.ChatID == input.ChatID &&
		message.SenderID == input.SenderID &&
		message.Type == input.Type &&
		message.Ciphertext == input.Ciphertext &&
		message.IV == input.IV &&
		sameJSONValue(message.Mentions, input.Mentions)
}

func sameJSONValue(left, right json.RawMessage) bool {
	var leftValue any
	var rightValue any
	if json.Unmarshal(left, &leftValue) == nil && json.Unmarshal(right, &rightValue) == nil {
		return reflect.DeepEqual(leftValue, rightValue)
	}
	return string(left) == string(right)
}

func (s *Store) getMessageByClientID(ctx context.Context, senderDeviceID, clientMessageID string) (domain.StoredMessage, bool, error) {
	message, err := scanMessage(s.pool.QueryRow(ctx, `
		SELECT `+messageColumns+`
		FROM messages
		WHERE sender_device_id = $1 AND client_msg_id = $2
	`, senderDeviceID, clientMessageID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.StoredMessage{}, false, nil
		}
		return domain.StoredMessage{}, false, fmt.Errorf("get idempotent message: %w", err)
	}
	keys, err := s.listMessageKeys(ctx, message.ID)
	if err != nil {
		return domain.StoredMessage{}, false, err
	}
	return domain.StoredMessage{Message: message, Keys: keys}, true, nil
}

func (s *Store) listMessageKeys(ctx context.Context, messageID string) ([]domain.MessageKey, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT message_id, device_id, user_id, wrapped_key, algorithm, created_at
		FROM message_keys
		WHERE message_id = $1
		ORDER BY device_id
	`, messageID)
	if err != nil {
		return nil, fmt.Errorf("list message keys: %w", err)
	}
	defer rows.Close()
	keys := make([]domain.MessageKey, 0)
	for rows.Next() {
		var key domain.MessageKey
		if err := rows.Scan(&key.MessageID, &key.DeviceID, &key.UserID, &key.WrappedKey, &key.Algorithm, &key.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan message key: %w", err)
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

func (s *Store) ListMessages(ctx context.Context, filter domain.MessageHistoryFilter) ([]domain.DeviceMessage, error) {
	if _, err := s.GetChatForUser(ctx, filter.ChatID, filter.UserID); err != nil {
		return nil, err
	}

	where := []string{"m.chat_id = $1", "m.chat_seq > $2"}
	args := []any{filter.ChatID, filter.AfterSeq}
	if filter.SenderID != "" {
		args = append(args, filter.SenderID)
		where = append(where, fmt.Sprintf("m.sender_id = $%d", len(args)))
	}
	if filter.Type != "" {
		args = append(args, filter.Type)
		where = append(where, fmt.Sprintf("m.type = $%d", len(args)))
	}
	if filter.CreatedFrom != nil {
		args = append(args, *filter.CreatedFrom)
		where = append(where, fmt.Sprintf("m.created_at >= $%d", len(args)))
	}
	if filter.CreatedUntil != nil {
		args = append(args, *filter.CreatedUntil)
		where = append(where, fmt.Sprintf("m.created_at <= $%d", len(args)))
	}
	args = append(args, filter.DeviceID, filter.UserID, filter.Limit)
	deviceArg, userArg, limitArg := len(args)-2, len(args)-1, len(args)
	where = append(where, fmt.Sprintf("m.chat_seq >= (SELECT visible_from_seq FROM chat_members WHERE chat_id = m.chat_id AND user_id = $%d AND left_at IS NULL)", userArg))

	query := `
		SELECT m.` + strings.ReplaceAll(messageColumns, ", ", ", m.") + `,
		       mk.message_id, mk.device_id, mk.user_id, mk.wrapped_key, mk.algorithm, mk.created_at,
		       ms.message_id, ms.user_id, ms.status, ms.delivered_at, ms.read_at, ms.updated_at
		FROM messages m
		LEFT JOIN message_keys mk ON mk.message_id = m.id AND mk.device_id = $` + fmt.Sprint(deviceArg) + `
		LEFT JOIN message_statuses ms ON ms.message_id = m.id AND ms.user_id = $` + fmt.Sprint(userArg) + `
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY m.chat_seq ASC
		LIMIT $` + fmt.Sprint(limitArg)

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list message history: %w", err)
	}
	defer rows.Close()

	items := make([]domain.DeviceMessage, 0)
	for rows.Next() {
		item, err := scanDeviceMessage(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func scanDeviceMessage(scanner rowScanner) (domain.DeviceMessage, error) {
	var item domain.DeviceMessage
	var mentions []byte
	var keyID, keyDeviceID, keyUserID, wrappedKey, keyAlgorithm *string
	var keyCreatedAt *time.Time
	var statusMessageID, statusUserID, statusValue *string
	var deliveredAt, readAt, statusUpdatedAt *time.Time
	err := scanner.Scan(
		&item.Message.ID, &item.Message.ChatID, &item.Message.SenderID, &item.Message.SenderDeviceID,
		&item.Message.ClientMsgID, &item.Message.ChatSeq, &item.Message.Type, &item.Message.Ciphertext,
		&item.Message.IV, &mentions, &item.Message.CreatedAt,
		&keyID, &keyDeviceID, &keyUserID, &wrappedKey, &keyAlgorithm, &keyCreatedAt,
		&statusMessageID, &statusUserID, &statusValue, &deliveredAt, &readAt, &statusUpdatedAt,
	)
	if err != nil {
		return domain.DeviceMessage{}, fmt.Errorf("scan device message: %w", err)
	}
	item.Message.Mentions = json.RawMessage(mentions)
	if keyID != nil {
		item.Key = &domain.MessageKey{MessageID: *keyID, DeviceID: *keyDeviceID, UserID: *keyUserID, WrappedKey: *wrappedKey, Algorithm: *keyAlgorithm, CreatedAt: *keyCreatedAt}
	}
	if statusMessageID != nil {
		item.Status = &domain.MessageReceipt{MessageID: *statusMessageID, UserID: *statusUserID, Status: domain.MessageStatus(*statusValue), DeliveredAt: deliveredAt, ReadAt: readAt, UpdatedAt: *statusUpdatedAt}
	}
	return item, nil
}

func (s *Store) GetDeviceMessage(ctx context.Context, messageID, userID, deviceID string) (domain.DeviceMessage, error) {
	items, err := s.listMessagesWhere(ctx, `m.id = $1`, userID, deviceID, messageID)
	if err != nil {
		return domain.DeviceMessage{}, err
	}
	if len(items) == 0 {
		return domain.DeviceMessage{}, domain.ErrMessageNotFound
	}
	return items[0], nil
}

func (s *Store) listMessagesWhere(ctx context.Context, condition, userID, deviceID string, values ...any) ([]domain.DeviceMessage, error) {
	args := append([]any{}, values...)
	args = append(args, deviceID, userID)
	deviceArg, userArg := len(args)-1, len(args)
	query := `
		SELECT m.` + strings.ReplaceAll(messageColumns, ", ", ", m.") + `,
		       mk.message_id, mk.device_id, mk.user_id, mk.wrapped_key, mk.algorithm, mk.created_at,
		       ms.message_id, ms.user_id, ms.status, ms.delivered_at, ms.read_at, ms.updated_at
		FROM messages m
		LEFT JOIN message_keys mk ON mk.message_id = m.id AND mk.device_id = $` + fmt.Sprint(deviceArg) + `
		LEFT JOIN message_statuses ms ON ms.message_id = m.id AND ms.user_id = $` + fmt.Sprint(userArg) + `
		WHERE ` + condition + ` LIMIT 1`
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("get device message: %w", err)
	}
	defer rows.Close()
	items := make([]domain.DeviceMessage, 0, 1)
	for rows.Next() {
		item, err := scanDeviceMessage(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) MarkMessageDelivered(ctx context.Context, input domain.MessageReceiptInput) (domain.MessageReceipt, error) {
	var receipt domain.MessageReceipt
	var status string
	err := s.pool.QueryRow(ctx, `
		INSERT INTO message_statuses (message_id, user_id, status, delivered_at, updated_at)
		VALUES ($1,$2,'delivered',$3,$3)
		ON CONFLICT (message_id, user_id) DO UPDATE SET
			status = CASE WHEN message_statuses.status = 'read' THEN 'read' ELSE 'delivered' END,
			delivered_at = COALESCE(message_statuses.delivered_at, EXCLUDED.delivered_at),
			updated_at = EXCLUDED.updated_at
		RETURNING message_id, user_id, status, delivered_at, read_at, updated_at
	`, input.MessageID, input.UserID, input.At).Scan(&receipt.MessageID, &receipt.UserID, &status, &receipt.DeliveredAt, &receipt.ReadAt, &receipt.UpdatedAt)
	if err != nil {
		return domain.MessageReceipt{}, fmt.Errorf("mark message delivered: %w", err)
	}
	receipt.Status = domain.MessageStatus(status)
	return receipt, nil
}

func (s *Store) MarkChatRead(ctx context.Context, chatID, userID string, upToSeq int64, at time.Time) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin mark read transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
		UPDATE chat_members
		SET last_read_seq = GREATEST(last_read_seq, $3)
		WHERE chat_id = $1 AND user_id = $2 AND left_at IS NULL
	`, chatID, userID, upToSeq); err != nil {
		return fmt.Errorf("update last read sequence: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE message_statuses ms
		SET status = 'read', read_at = COALESCE(ms.read_at, $4), delivered_at = COALESCE(ms.delivered_at, $4), updated_at = $4
		FROM messages m
		WHERE ms.message_id = m.id
		  AND m.chat_id = $1
		  AND m.chat_seq <= $2
		  AND ms.user_id = $3
	`, chatID, upToSeq, userID, at); err != nil {
		return fmt.Errorf("mark messages read: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit mark read: %w", err)
	}
	return nil
}

func (s *Store) CountUnreadMessages(ctx context.Context, userID string) (int, error) {
	var count int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM chat_members cm JOIN messages m ON m.chat_id=cm.chat_id WHERE cm.user_id=$1 AND cm.left_at IS NULL AND m.sender_id<>$1 AND m.chat_seq>cm.last_read_seq AND m.chat_seq>=cm.visible_from_seq`, userID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count unread messages: %w", err)
	}
	return count, nil
}
