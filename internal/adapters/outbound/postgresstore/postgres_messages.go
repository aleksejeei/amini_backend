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
		&message.Seq,
		&message.Type,
		&message.Data,
		&message.IV,
		&mentions,
		&message.CreatedAt,
	)
	message.Mentions = json.RawMessage(mentions)
	return message, err
}

const messageColumns = `id::text, chat_id, sender_id::text, sender_device_id::text, client_msg_id::text, seq, type, data, iv, mentions, created_at`
const aliasedMessageColumns = `m.id::text, m.chat_id, m.sender_id::text, m.sender_device_id::text, m.client_msg_id::text, m.seq, m.type, m.data, m.iv, m.mentions, m.created_at`

func (s *Store) SaveEncryptedMessage(ctx context.Context, input domain.NewMessageRecord, eventFactories ...domain.MessageEventFactory) (domain.StoredMessage, bool, error) {
	if existing, found, err := s.getMessageByClientID(ctx, input.SenderDeviceID, input.ClientMsgID); err != nil {
		return domain.StoredMessage{}, false, err
	} else if found {
		if sameEncryptedMessage(existing, input) {
			return existing, true, nil
		}
		return domain.StoredMessage{}, false, domain.ErrConflict
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.StoredMessage{}, false, fmt.Errorf("begin save message transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	keyOwners, err := validateMessageRecipientStateTx(ctx, tx, input)
	if err != nil {
		return domain.StoredMessage{}, false, err
	}

	if err := lockGlobalSequenceTx(ctx, tx); err != nil {
		return domain.StoredMessage{}, false, err
	}
	message, err := scanMessage(tx.QueryRow(ctx, `
		INSERT INTO messages (id, chat_id, sender_id, sender_device_id, client_msg_id, type, data, iv, mentions, created_at)
		VALUES ($1::uuid,$2,$3::uuid,$4::uuid,$5::uuid,$6,$7,$8,$9::jsonb,$10)
		RETURNING `+messageColumns,
		input.ID, input.ChatID, input.SenderID, input.SenderDeviceID, input.ClientMsgID,
		input.Type, input.Data, input.IV, string(input.Mentions), input.CreatedAt,
	))
	if err != nil {
		if isUniqueViolation(err) {
			_ = tx.Rollback(ctx)
			if existing, found, lookupErr := s.getMessageByClientID(ctx, input.SenderDeviceID, input.ClientMsgID); lookupErr == nil && found && sameEncryptedMessage(existing, input) {
				return existing, true, nil
			}
			return domain.StoredMessage{}, false, domain.ErrConflict
		}
		return domain.StoredMessage{}, false, fmt.Errorf("insert encrypted message: %w", err)
	}

	keys := make([]domain.MessageKey, 0, len(input.Keys))
	for _, key := range input.Keys {
		userID := keyOwners[key.DeviceID]
		var inserted domain.MessageKey
		if err := tx.QueryRow(ctx, `
			INSERT INTO message_keys (message_id, device_id, user_id, key, algorithm, created_at)
			VALUES ($1::uuid,$2::uuid,$3::uuid,$4,$5,$6)
			RETURNING message_id::text, device_id::text, user_id::text, key, algorithm, created_at
		`, message.ID, key.DeviceID, userID, key.Key, "RSA-OAEP-SHA-256", input.CreatedAt).Scan(
			&inserted.MessageID, &inserted.DeviceID, &inserted.UserID, &inserted.Key, &inserted.Algorithm, &inserted.CreatedAt,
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
			VALUES ($1::uuid,$2::uuid,'sent',$3)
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

type recipientDeviceState struct {
	userID    string
	keyed     bool
	algorithm string
}

func validateMessageRecipientStateTx(ctx context.Context, tx pgx.Tx, input domain.NewMessageRecord) (map[string]string, error) {
	var chatID string
	if err := tx.QueryRow(ctx, `SELECT id FROM chats WHERE id = $1 FOR UPDATE`, input.ChatID).Scan(&chatID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrChatNotFound
		}
		return nil, fmt.Errorf("lock chat for message validation: %w", err)
	}

	memberRows, err := tx.Query(ctx, `
		SELECT user_id::text
		FROM chat_members
		WHERE chat_id = $1 AND left_at IS NULL
		ORDER BY user_id
		FOR UPDATE
	`, input.ChatID)
	if err != nil {
		return nil, fmt.Errorf("lock chat members for message validation: %w", err)
	}
	activeMembers := make(map[string]bool)
	for memberRows.Next() {
		var userID string
		if err := memberRows.Scan(&userID); err != nil {
			memberRows.Close()
			return nil, fmt.Errorf("scan active chat member: %w", err)
		}
		activeMembers[userID] = true
	}
	memberRows.Close()
	if err := memberRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active chat members: %w", err)
	}
	if !activeMembers[input.SenderID] {
		return nil, domain.ErrNotChatMember
	}
	if len(activeMembers) != len(input.ParticipantIDs) {
		return nil, domain.ErrConflict
	}
	for _, participantID := range input.ParticipantIDs {
		if !activeMembers[participantID] {
			return nil, domain.ErrConflict
		}
	}

	participantIDs := make([]string, 0, len(activeMembers))
	for participantID := range activeMembers {
		participantIDs = append(participantIDs, participantID)
	}
	deviceRows, err := tx.Query(ctx, `
		SELECT id::text,user_id::text,(pubkey IS NOT NULL),key_algorithm
		FROM devices
		WHERE user_id = ANY($1::uuid[]) AND revoked_at IS NULL
		ORDER BY id
		FOR UPDATE
	`, participantIDs)
	if err != nil {
		return nil, fmt.Errorf("lock recipient devices for message validation: %w", err)
	}
	devices := make(map[string]recipientDeviceState)
	keyedCount := 0
	for deviceRows.Next() {
		var deviceID string
		var state recipientDeviceState
		if err := deviceRows.Scan(&deviceID, &state.userID, &state.keyed, &state.algorithm); err != nil {
			deviceRows.Close()
			return nil, fmt.Errorf("scan recipient device: %w", err)
		}
		devices[deviceID] = state
		if state.keyed {
			keyedCount++
		}
	}
	deviceRows.Close()
	if err := deviceRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate recipient devices: %w", err)
	}

	if len(input.Keys) != keyedCount {
		return nil, domain.ErrKeyMismatch
	}
	keyOwners := make(map[string]string, len(input.Keys))
	seen := make(map[string]bool, len(input.Keys))
	for _, key := range input.Keys {
		state, ok := devices[key.DeviceID]
		if !ok || !state.keyed || seen[key.DeviceID] || state.algorithm != "RSA-OAEP-SHA-256" {
			return nil, domain.ErrKeyMismatch
		}
		seen[key.DeviceID] = true
		keyOwners[key.DeviceID] = state.userID
	}
	return keyOwners, nil
}

func sameEncryptedMessage(stored domain.StoredMessage, input domain.NewMessageRecord) bool {
	message := stored.Message
	if message.ChatID != input.ChatID ||
		message.SenderID != input.SenderID ||
		message.Type != input.Type ||
		message.Data != input.Data ||
		message.IV != input.IV ||
		!sameJSONValue(message.Mentions, input.Mentions) {
		return false
	}
	if len(stored.Keys) != len(input.Keys) {
		return false
	}
	existing := make(map[string]string, len(stored.Keys))
	for _, key := range stored.Keys {
		existing[key.DeviceID] = key.Key
	}
	for _, key := range input.Keys {
		if existing[key.DeviceID] != key.Key {
			return false
		}
	}
	return true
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
		WHERE sender_device_id = $1::uuid AND client_msg_id = $2::uuid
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
		SELECT message_id::text, device_id::text, user_id::text, key, algorithm, created_at
		FROM message_keys
		WHERE message_id = $1::uuid AND NOT restored
		ORDER BY device_id
	`, messageID)
	if err != nil {
		return nil, fmt.Errorf("list message keys: %w", err)
	}
	defer rows.Close()
	keys := make([]domain.MessageKey, 0)
	for rows.Next() {
		var key domain.MessageKey
		if err := rows.Scan(&key.MessageID, &key.DeviceID, &key.UserID, &key.Key, &key.Algorithm, &key.CreatedAt); err != nil {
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

	args := []any{filter.ChatID, filter.UserID, filter.DeviceID}
	where := []string{
		"m.chat_id = $1",
		"m.seq >= (SELECT visible_from_seq FROM chat_members WHERE chat_id = m.chat_id AND user_id = $2::uuid AND left_at IS NULL)",
	}
	if filter.BeforeCreatedAt != nil {
		args = append(args, *filter.BeforeCreatedAt, filter.BeforeID)
		timeArg, idArg := len(args)-1, len(args)
		where = append(where, fmt.Sprintf("(m.created_at < $%d OR (m.created_at = $%d AND m.id < $%d::uuid))", timeArg, timeArg, idArg))
	}
	if filter.SenderID != "" {
		args = append(args, filter.SenderID)
		where = append(where, fmt.Sprintf("m.sender_id = $%d::uuid", len(args)))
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
	args = append(args, filter.Limit)
	limitArg := len(args)

	query := `
		SELECT ` + aliasedMessageColumns + `,
		       mk.message_id::text, mk.device_id::text, mk.user_id::text, mk.key, mk.algorithm, mk.created_at,
		       COALESCE((
		           SELECT CASE
		               WHEN bool_or(ms.status = 'read') THEN 'read'
		               WHEN bool_or(ms.status = 'delivered') THEN 'delivered'
		               ELSE 'sent'
		           END
		           FROM message_statuses ms
		           WHERE ms.message_id = m.id AND ms.user_id <> m.sender_id
		       ), 'sent') AS aggregate_status
		FROM messages m
		LEFT JOIN message_keys mk ON mk.message_id = m.id AND mk.device_id = $3::uuid
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY m.created_at DESC, m.id DESC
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
	var keyID, keyDeviceID, keyUserID, messageKey, keyAlgorithm *string
	var keyCreatedAt *time.Time
	var aggregateStatus string
	err := scanner.Scan(
		&item.Message.ID, &item.Message.ChatID, &item.Message.SenderID, &item.Message.SenderDeviceID,
		&item.Message.ClientMsgID, &item.Message.Seq, &item.Message.Type, &item.Message.Data,
		&item.Message.IV, &mentions, &item.Message.CreatedAt,
		&keyID, &keyDeviceID, &keyUserID, &messageKey, &keyAlgorithm, &keyCreatedAt,
		&aggregateStatus,
	)
	if err != nil {
		return domain.DeviceMessage{}, fmt.Errorf("scan device message: %w", err)
	}
	item.Message.Mentions = json.RawMessage(mentions)
	if keyID != nil {
		item.Key = &domain.MessageKey{MessageID: *keyID, DeviceID: *keyDeviceID, UserID: *keyUserID, Key: *messageKey, Algorithm: *keyAlgorithm, CreatedAt: *keyCreatedAt}
	}
	item.Status = domain.MessageStatus(aggregateStatus)
	return item, nil
}

func (s *Store) GetDeviceMessage(ctx context.Context, messageID, userID, deviceID string) (domain.DeviceMessage, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT `+aliasedMessageColumns+`,
		       mk.message_id::text, mk.device_id::text, mk.user_id::text, mk.key, mk.algorithm, mk.created_at,
		       COALESCE((
		           SELECT CASE
		               WHEN bool_or(ms.status = 'read') THEN 'read'
		               WHEN bool_or(ms.status = 'delivered') THEN 'delivered'
		               ELSE 'sent'
		           END
		           FROM message_statuses ms
		           WHERE ms.message_id = m.id AND ms.user_id <> m.sender_id
		       ), 'sent') AS aggregate_status
		FROM messages m
		JOIN chat_members cm ON cm.chat_id = m.chat_id AND cm.user_id = $2::uuid AND cm.left_at IS NULL
		LEFT JOIN message_keys mk ON mk.message_id = m.id AND mk.device_id = $3::uuid
		WHERE m.id = $1::uuid AND m.seq >= cm.visible_from_seq
		LIMIT 1
	`, messageID, userID, deviceID)
	item, err := scanDeviceMessage(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.DeviceMessage{}, domain.ErrMessageNotFound
		}
		return domain.DeviceMessage{}, err
	}
	return item, nil
}

func (s *Store) MarkMessageDelivered(ctx context.Context, input domain.MessageReceiptInput) (domain.MessageReceipt, error) {
	var receipt domain.MessageReceipt
	var status string
	err := s.pool.QueryRow(ctx, `
		INSERT INTO message_statuses (message_id, user_id, status, delivered_at, updated_at)
		VALUES ($1::uuid,$2::uuid,'delivered',$3,$3)
		ON CONFLICT (message_id, user_id) DO UPDATE SET
			status = CASE WHEN message_statuses.status = 'read' THEN 'read' ELSE 'delivered' END,
			delivered_at = COALESCE(message_statuses.delivered_at, EXCLUDED.delivered_at),
			updated_at = EXCLUDED.updated_at
		RETURNING message_id::text, user_id::text, status, delivered_at, read_at, updated_at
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
	tag, err := tx.Exec(ctx, `
		UPDATE chat_members
		SET last_read_seq = GREATEST(last_read_seq, $3)
		WHERE chat_id = $1 AND user_id = $2::uuid AND left_at IS NULL
	`, chatID, userID, upToSeq)
	if err != nil {
		return fmt.Errorf("update last read sequence: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotChatMember
	}
	if _, err := tx.Exec(ctx, `
		UPDATE message_statuses ms
		SET status = 'read', read_at = COALESCE(ms.read_at, $4), delivered_at = COALESCE(ms.delivered_at, $4), updated_at = $4
		FROM messages m
		WHERE ms.message_id = m.id
		  AND m.chat_id = $1
		  AND m.seq <= $2
		  AND ms.user_id = $3::uuid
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
	err := s.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM chat_members cm
		JOIN messages m ON m.chat_id = cm.chat_id
		WHERE cm.user_id = $1::uuid
		  AND cm.left_at IS NULL
		  AND m.sender_id <> $1::uuid
		  AND m.seq > cm.last_read_seq
		  AND m.seq >= cm.visible_from_seq
	`, userID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count unread messages: %w", err)
	}
	return count, nil
}

func (s *Store) CountUnreadMessagesInChat(ctx context.Context, chatID, userID string) (int, error) {
	var count int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM chat_members cm
		JOIN messages m ON m.chat_id = cm.chat_id
		WHERE cm.chat_id = $1
		  AND cm.user_id = $2::uuid
		  AND cm.left_at IS NULL
		  AND m.sender_id <> $2::uuid
		  AND m.seq > cm.last_read_seq
		  AND m.seq >= cm.visible_from_seq
	`, chatID, userID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count unread messages in chat: %w", err)
	}
	return count, nil
}
