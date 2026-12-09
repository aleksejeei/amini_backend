package application

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"amini/internal/domain"

	"github.com/google/uuid"
)

const maxEncryptedEnvelopeBytes = 16 * 1024

type MessageService struct {
	chats     domain.ChatRepository
	messages  domain.MessageRepository
	devices   domain.DeviceRepository
	publisher domain.RealtimePublisher
}

type SendMessageInput struct {
	UserID       string
	DeviceID     string
	ChatID       string
	ToUserID     string
	ClientMsgID  string
	Type         string
	Ciphertext   string
	IV           string
	Keys         []domain.MessageKeyInput
	Mentions     []string
	ChatResolver interface {
		CreateDirectChat(context.Context, string, string, domain.SecurityContext) (domain.ChatWithMembers, error)
	}
}

type SendMessageResult struct {
	Stored    domain.StoredMessage
	Chat      domain.ChatWithMembers
	Duplicate bool
}

func NewMessageService(chats domain.ChatRepository, messages domain.MessageRepository, devices domain.DeviceRepository, publisher domain.RealtimePublisher) *MessageService {
	return &MessageService{chats: chats, messages: messages, devices: devices, publisher: publisher}
}

func (s *MessageService) SendMessage(ctx context.Context, input SendMessageInput) (SendMessageResult, error) {
	chatID := strings.TrimSpace(input.ChatID)
	if chatID != "" && strings.TrimSpace(input.ToUserID) != "" {
		return SendMessageResult{}, domain.NewValidationError("to", "must be empty when chat_id is provided")
	}
	for index := range input.Keys {
		input.Keys[index].DeviceID = strings.TrimSpace(input.Keys[index].DeviceID)
		input.Keys[index].WrappedKey = strings.TrimSpace(input.Keys[index].WrappedKey)
		input.Keys[index].Algorithm = strings.TrimSpace(input.Keys[index].Algorithm)
	}
	var chat domain.ChatWithMembers
	var err error
	if chatID != "" {
		if err := validateUUID(chatID, "chat_id"); err != nil {
			return SendMessageResult{}, err
		}
		chat, err = s.chats.GetChatForUser(ctx, chatID, input.UserID)
	} else {
		if input.ChatResolver == nil {
			return SendMessageResult{}, domain.NewValidationError("chat_id", "is required")
		}
		if err := validateUUID(strings.TrimSpace(input.ToUserID), "to"); err != nil {
			return SendMessageResult{}, err
		}
		chat, err = input.ChatResolver.CreateDirectChat(ctx, input.UserID, strings.TrimSpace(input.ToUserID), domain.SecurityContext{})
	}
	if err != nil {
		return SendMessageResult{}, err
	}
	violations := validateEncryptedMessageInput(input)
	if len(violations) > 0 {
		return SendMessageResult{}, domain.NewValidationErrors(violations)
	}

	participantIDs := make([]string, 0, len(chat.Members))
	requiredDevices := make(map[string]bool)
	for _, member := range chat.Members {
		participantIDs = append(participantIDs, member.UserID)
		activeDevices, err := s.devices.ListActiveDevicesByUser(ctx, member.UserID)
		if err != nil {
			return SendMessageResult{}, err
		}
		for _, device := range activeDevices {
			requiredDevices[device.ID] = true
		}
	}
	if !requiredDevices[input.DeviceID] {
		return SendMessageResult{}, domain.ErrDeviceNotFound
	}
	if !exactKeyDevices(input.Keys, requiredDevices) {
		return SendMessageResult{}, domain.ErrKeyMismatch
	}

	mentions := input.Mentions
	if mentions == nil {
		mentions = []string{}
	}
	mentionsJSON, err := json.Marshal(mentions)
	if err != nil {
		return SendMessageResult{}, err
	}
	record := domain.NewMessageRecord{
		ID: uuid.NewString(), ChatID: chat.Chat.ID, SenderID: input.UserID, SenderDeviceID: input.DeviceID,
		ClientMsgID: strings.TrimSpace(input.ClientMsgID), Type: "text", Ciphertext: strings.TrimSpace(input.Ciphertext),
		IV: strings.TrimSpace(input.IV), Mentions: mentionsJSON, CreatedAt: time.Now().UTC(), Keys: input.Keys,
		ParticipantIDs: participantIDs,
	}
	stored, duplicate, err := s.messages.SaveEncryptedMessage(ctx, record)
	if err != nil {
		return SendMessageResult{}, err
	}
	result := SendMessageResult{Stored: stored, Chat: chat, Duplicate: duplicate}
	if !duplicate {
		s.publishMessage(savedMessagePayload(stored, ""), input.UserID, input.DeviceID, stored.Keys)
	}
	return result, nil
}

func validateEncryptedMessageInput(input SendMessageInput) []domain.FieldViolation {
	violations := make([]domain.FieldViolation, 0, 6)
	if err := validateUUID(strings.TrimSpace(input.ClientMsgID), "client_msg_id"); err != nil {
		if validationErr, ok := err.(*domain.ValidationError); ok {
			violations = append(violations, validationErr.Violations...)
		}
	}
	if input.Type != "text" {
		violations = append(violations, domain.FieldViolation{Field: "type", Reason: "must be text"})
	}
	ciphertext, err := base64.StdEncoding.DecodeString(strings.TrimSpace(input.Ciphertext))
	if err != nil || len(ciphertext) < 16 {
		violations = append(violations, domain.FieldViolation{Field: "ciphertext", Reason: "must be valid base64 AES-GCM ciphertext"})
	}
	iv, err := base64.StdEncoding.DecodeString(strings.TrimSpace(input.IV))
	if err != nil || len(iv) != 12 {
		violations = append(violations, domain.FieldViolation{Field: "iv", Reason: "must be base64-encoded 96-bit IV"})
	}
	envelopeSize := len(input.Ciphertext) + len(input.IV)
	seenKeys := make(map[string]bool)
	for _, key := range input.Keys {
		if err := validateUUID(strings.TrimSpace(key.DeviceID), "keys.device_id"); err != nil {
			violations = append(violations, domain.FieldViolation{Field: "keys.device_id", Reason: "must be a valid UUID"})
		}
		if seenKeys[key.DeviceID] {
			violations = append(violations, domain.FieldViolation{Field: "keys", Reason: "must not contain duplicate devices"})
		}
		seenKeys[key.DeviceID] = true
		if key.Algorithm != "RSA-OAEP-SHA-256" {
			violations = append(violations, domain.FieldViolation{Field: "keys.algorithm", Reason: "must be RSA-OAEP-SHA-256"})
		}
		wrapped, err := base64.StdEncoding.DecodeString(strings.TrimSpace(key.WrappedKey))
		if err != nil || len(wrapped) < 256 || len(wrapped) > 1024 {
			violations = append(violations, domain.FieldViolation{Field: "keys.wrapped_key", Reason: "must be base64 RSA-OAEP wrapped key"})
		}
		envelopeSize += len(key.WrappedKey)
	}
	if envelopeSize > maxEncryptedEnvelopeBytes {
		violations = append(violations, domain.FieldViolation{Field: "ciphertext", Reason: "encrypted envelope must not exceed 16 KiB"})
	}
	for _, mention := range input.Mentions {
		if _, err := uuid.Parse(mention); err != nil {
			violations = append(violations, domain.FieldViolation{Field: "mentions", Reason: "must contain user UUIDs"})
		}
	}
	return violations
}

func exactKeyDevices(keys []domain.MessageKeyInput, required map[string]bool) bool {
	if len(keys) != len(required) {
		return false
	}
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		if !required[key.DeviceID] || seen[key.DeviceID] {
			return false
		}
		seen[key.DeviceID] = true
	}
	return len(seen) == len(required)
}

func savedMessagePayload(stored domain.StoredMessage, deviceID string) map[string]any {
	payload := map[string]any{
		"id": stored.Message.ID, "chat_id": stored.Message.ChatID, "sender_id": stored.Message.SenderID,
		"sender_device_id": stored.Message.SenderDeviceID, "client_msg_id": stored.Message.ClientMsgID,
		"chat_seq": stored.Message.ChatSeq, "type": stored.Message.Type, "ciphertext": stored.Message.Ciphertext,
		"iv": stored.Message.IV, "mentions": stored.Message.Mentions, "created_at": stored.Message.CreatedAt,
	}
	if deviceID != "" {
		for _, key := range stored.Keys {
			if key.DeviceID == deviceID {
				payload["key"] = map[string]any{"device_id": key.DeviceID, "wrapped_key": key.WrappedKey, "algorithm": key.Algorithm}
			}
		}
	}
	return payload
}

func (s *MessageService) publishMessage(basePayload map[string]any, senderID, senderDeviceID string, keys []domain.MessageKey) {
	if s.publisher == nil {
		return
	}
	for _, key := range keys {
		payload := clonePayload(basePayload)
		payload["key"] = map[string]any{"device_id": key.DeviceID, "wrapped_key": key.WrappedKey, "algorithm": key.Algorithm}
		if key.UserID == senderID {
			if key.DeviceID != senderDeviceID {
				s.publisher.PublishToDevice(key.DeviceID, domain.RealtimeEvent{Type: "message_sync", Payload: payload})
			}
			continue
		}
		s.publisher.PublishToDevice(key.DeviceID, domain.RealtimeEvent{Type: "message", Payload: payload})
	}
	notified := make(map[string]bool)
	for _, key := range keys {
		if key.UserID == senderID || notified[key.UserID] {
			continue
		}
		notified[key.UserID] = true
		count, err := s.messages.CountUnreadMessages(context.Background(), key.UserID)
		if err != nil {
			continue
		}
		for _, target := range keys {
			if target.UserID != key.UserID {
				continue
			}
			s.publisher.PublishToDevice(target.DeviceID, domain.RealtimeEvent{Type: "unread_update", Payload: map[string]any{"unread_count": count}})
			s.publisher.PublishToDevice(target.DeviceID, domain.RealtimeEvent{Type: "notification", Payload: map[string]any{"chat_id": basePayload["chat_id"], "message_id": basePayload["id"], "sender_id": senderID, "priority": "normal"}})
		}
	}
}

func clonePayload(input map[string]any) map[string]any {
	cloned := make(map[string]any, len(input)+1)
	for key, value := range input {
		cloned[key] = value
	}
	return cloned
}

func (s *MessageService) History(ctx context.Context, filter domain.MessageHistoryFilter) ([]domain.DeviceMessage, error) {
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	return s.messages.ListMessages(ctx, filter)
}

func (s *MessageService) AckDelivered(ctx context.Context, userID, deviceID, messageID string) error {
	if err := validateUUID(messageID, "message_id"); err != nil {
		return err
	}
	item, err := s.messages.GetDeviceMessage(ctx, messageID, userID, deviceID)
	if err != nil {
		return err
	}
	if item.Message.SenderID == userID {
		return domain.ErrAccessDenied
	}
	if _, err := s.chats.GetChatForUser(ctx, item.Message.ChatID, userID); err != nil {
		return err
	}
	receipt, err := s.messages.MarkMessageDelivered(ctx, domain.MessageReceiptInput{MessageID: messageID, UserID: userID, Status: domain.MessageStatusDelivered, At: time.Now().UTC()})
	if err != nil {
		return err
	}
	s.publishStatus(item.Message.ChatID, item.Message.SenderID, map[string]any{"chat_id": item.Message.ChatID, "message_id": messageID, "chat_seq": item.Message.ChatSeq, "user_id": userID, "status": receipt.Status, "delivered_at": receipt.DeliveredAt})
	return nil
}

func (s *MessageService) MarkRead(ctx context.Context, userID, deviceID, chatID string, upToSeq int64) error {
	if err := validateUUID(chatID, "chat_id"); err != nil {
		return err
	}
	if upToSeq < 0 {
		return domain.NewValidationError("up_to_seq", "must be non-negative")
	}
	chat, err := s.chats.GetChatForUser(ctx, chatID, userID)
	if err != nil {
		return err
	}
	if err := s.messages.MarkChatRead(ctx, chatID, userID, upToSeq, time.Now().UTC()); err != nil {
		return err
	}
	for _, member := range chat.Members {
		if member.UserID != userID {
			s.publishStatus(chatID, member.UserID, map[string]any{"chat_id": chatID, "up_to_seq": upToSeq, "user_id": userID, "status": "read"})
		}
	}
	_ = deviceID
	return nil
}

func (s *MessageService) publishStatus(chatID, senderUserID string, payload map[string]any) {
	if s.publisher == nil {
		return
	}
	devices, err := s.devices.ListActiveDevicesByUser(context.Background(), senderUserID)
	if err != nil {
		return
	}
	for _, device := range devices {
		s.publisher.PublishToDevice(device.ID, domain.RealtimeEvent{Type: "status_update", Payload: payload})
	}
	_ = chatID
}
