package application

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"amini/internal/domain"

	"github.com/google/uuid"
)

const maxEncryptedMessageBytes = 16 * 1024

type MessageService struct {
	chats     domain.ChatRepository
	messages  domain.MessageRepository
	devices   domain.DeviceRepository
	publisher domain.RealtimePublisher
	events    *SyncEventService
	push      *PushService
}

type SendMessageInput struct {
	UserID       string
	Security     domain.SecurityContext
	DeviceID     string
	ChatID       string
	ToUserID     string
	ClientMsgID  string
	Type         string
	Data         string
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

func NewMessageService(chats domain.ChatRepository, messages domain.MessageRepository, devices domain.DeviceRepository, events *SyncEventService, publisher domain.RealtimePublisher, push ...*PushService) *MessageService {
	service := &MessageService{chats: chats, messages: messages, devices: devices, events: events, publisher: publisher}
	if len(push) > 0 {
		service.push = push[0]
	}
	return service
}

func (s *MessageService) SendMessage(ctx context.Context, input SendMessageInput) (SendMessageResult, error) {
	chatID := strings.TrimSpace(input.ChatID)
	if chatID != "" && strings.TrimSpace(input.ToUserID) != "" {
		return SendMessageResult{}, domain.NewValidationError("to", "must be empty when chat_id is provided")
	}
	for index := range input.Keys {
		input.Keys[index].DeviceID = strings.TrimSpace(input.Keys[index].DeviceID)
		input.Keys[index].Key = strings.TrimSpace(input.Keys[index].Key)
	}
	sort.Slice(input.Keys, func(i, j int) bool { return input.Keys[i].DeviceID < input.Keys[j].DeviceID })
	var chat domain.ChatWithMembers
	var err error
	if chatID != "" {
		if err := validateChatID(chatID); err != nil {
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
		chat, err = input.ChatResolver.CreateDirectChat(ctx, input.UserID, strings.TrimSpace(input.ToUserID), input.Security)
	}
	if err != nil {
		return SendMessageResult{}, err
	}
	if decoded, decodeErr := base64.StdEncoding.DecodeString(strings.TrimSpace(input.Data)); decodeErr == nil && len(decoded) > maxEncryptedMessageBytes {
		return SendMessageResult{}, domain.ErrMessageTooLong
	}
	violations := validateEncryptedMessageInput(input)
	if len(violations) > 0 {
		return SendMessageResult{}, domain.NewValidationErrors(violations)
	}

	participantIDs := make([]string, 0, len(chat.Members))
	requiredDevices := make(map[string]bool)
	memberIDs := make(map[string]bool, len(chat.Members))
	for _, member := range chat.Members {
		participantIDs = append(participantIDs, member.UserID)
		memberIDs[member.UserID] = true
		activeDevices, err := s.devices.ListActiveDevicesByUser(ctx, member.UserID)
		if err != nil {
			return SendMessageResult{}, err
		}
		for _, device := range activeDevices {
			if device.HasKey() {
				requiredDevices[device.ID] = true
			}
		}
	}
	for _, mention := range input.Mentions {
		if !memberIDs[mention] {
			return SendMessageResult{}, domain.NewValidationError("mentions", "must reference active chat members")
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
		ClientMsgID: strings.TrimSpace(input.ClientMsgID), Type: input.Type, Data: strings.TrimSpace(input.Data),
		IV: strings.TrimSpace(input.IV), Mentions: mentionsJSON, CreatedAt: time.Now().UTC(), Keys: input.Keys,
		ParticipantIDs: participantIDs,
	}
	stored, duplicate, err := s.messages.SaveEncryptedMessage(ctx, record, func(stored domain.StoredMessage) []domain.NewDeviceEventRecord {
		return buildMessageDeviceEvents(stored, input.UserID, input.DeviceID)
	})
	if err != nil {
		return SendMessageResult{}, err
	}
	result := SendMessageResult{Stored: stored, Chat: chat, Duplicate: duplicate}
	if !duplicate {
		events := buildMessageDeviceEvents(stored, input.UserID, input.DeviceID)
		PublishLiveEvents(s.publisher, events)
		s.publishUnreadUpdates(ctx, stored, input.UserID)
		if s.push != nil {
			s.push.NotifyNewMessage(ctx, stored, chat.Members)
		}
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
	if input.Type != "text" && input.Type != "file" {
		violations = append(violations, domain.FieldViolation{Field: "type", Reason: "must be text or file"})
	}
	if err := validateBase64Field(strings.TrimSpace(input.Data), "data", maxEncryptedMessageBytes); err != nil {
		if validationErr, ok := err.(*domain.ValidationError); ok {
			violations = append(violations, validationErr.Violations...)
		}
	}
	if err := validateIV(strings.TrimSpace(input.IV)); err != nil {
		if validationErr, ok := err.(*domain.ValidationError); ok {
			violations = append(violations, validationErr.Violations...)
		}
	}
	seenKeys := make(map[string]bool)
	for _, key := range input.Keys {
		if err := validateUUID(strings.TrimSpace(key.DeviceID), "keys.device_id"); err != nil {
			violations = append(violations, domain.FieldViolation{Field: "keys.device_id", Reason: "must be a valid UUID"})
		}
		if seenKeys[key.DeviceID] {
			violations = append(violations, domain.FieldViolation{Field: "keys", Reason: "must not contain duplicate devices"})
		}
		seenKeys[key.DeviceID] = true
		wrapped, err := base64.StdEncoding.DecodeString(strings.TrimSpace(key.Key))
		if err != nil || len(wrapped) < 256 || len(wrapped) > 512 {
			violations = append(violations, domain.FieldViolation{Field: "keys.key", Reason: "must be base64 RSA-OAEP wrapped key"})
		}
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
		"id":               stored.Message.ID,
		"chat_id":          stored.Message.ChatID,
		"sender_id":        stored.Message.SenderID,
		"sender_device_id": stored.Message.SenderDeviceID,
		"client_msg_id":    stored.Message.ClientMsgID,
		"seq":              stored.Message.Seq,
		"type":             stored.Message.Type,
		"data":             stored.Message.Data,
		"iv":               stored.Message.IV,
		"mentions":         stored.Message.Mentions,
		"created_at":       unixMillis(stored.Message.CreatedAt),
	}
	if deviceID != "" {
		for _, key := range stored.Keys {
			if key.DeviceID == deviceID {
				payload["key"] = key.Key
			}
		}
	}
	return payload
}

func buildMessageDeviceEvents(stored domain.StoredMessage, senderID, senderDeviceID string) []domain.NewDeviceEventRecord {
	basePayload := savedMessagePayload(stored, "")
	events := make([]domain.NewDeviceEventRecord, 0, len(stored.Keys)*2)
	for _, key := range stored.Keys {
		payload := clonePayload(basePayload)
		payload["key"] = key.Key
		eventType := "message"
		if key.UserID == senderID {
			if key.DeviceID == senderDeviceID {
				continue
			}
			eventType = "message_sync"
		}
		if encoded, err := json.Marshal(payload); err == nil {
			events = append(events, domain.NewDeviceEventRecord{DeviceID: key.DeviceID, EventType: eventType, Payload: encoded})
		}
		if key.UserID != senderID {
			notification := map[string]any{
				"chat_id":    stored.Message.ChatID,
				"message_id": stored.Message.ID,
				"sender_id":  senderID,
				"priority":   "normal",
			}
			if encoded, err := json.Marshal(notification); err == nil {
				events = append(events, domain.NewDeviceEventRecord{DeviceID: key.DeviceID, EventType: "notification", Payload: encoded})
			}
		}
	}
	return events
}

func (s *MessageService) publishUnreadUpdates(ctx context.Context, stored domain.StoredMessage, senderID string) {
	notified := make(map[string]bool)
	for _, key := range stored.Keys {
		if key.UserID == senderID || notified[key.UserID] {
			continue
		}
		notified[key.UserID] = true
		count, err := s.messages.CountUnreadMessagesInChat(ctx, stored.Message.ChatID, key.UserID)
		if err != nil {
			continue
		}
		deviceIDs := make([]string, 0)
		for _, target := range stored.Keys {
			if target.UserID == key.UserID {
				deviceIDs = append(deviceIDs, target.DeviceID)
			}
		}
		payload := map[string]any{"chat_id": stored.Message.ChatID, "count": count}
		if s.events != nil {
			_ = s.events.PublishToDevices(ctx, deviceIDs, "unread_update", payload)
			continue
		}
		if s.publisher != nil {
			for _, deviceID := range deviceIDs {
				s.publisher.PublishToDevice(deviceID, domain.RealtimeEvent{Type: "unread_update", Payload: payload})
			}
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
	at := time.Now().UTC()
	if receipt.DeliveredAt != nil {
		at = *receipt.DeliveredAt
	}
	s.publishStatusToUser(ctx, item.Message.SenderID, map[string]any{
		"message_id": messageID,
		"chat_id":    item.Message.ChatID,
		"status":     string(receipt.Status),
		"by":         userID,
		"at":         unixMillis(at),
	})
	return nil
}

func (s *MessageService) MarkRead(ctx context.Context, userID, deviceID, chatID, upToMessageID string) error {
	if err := validateChatID(strings.TrimSpace(chatID)); err != nil {
		return err
	}
	if err := validateUUID(strings.TrimSpace(upToMessageID), "up_to_message_id"); err != nil {
		return err
	}
	item, err := s.messages.GetDeviceMessage(ctx, upToMessageID, userID, deviceID)
	if err != nil {
		return err
	}
	if item.Message.ChatID != chatID {
		return domain.NewValidationError("up_to_message_id", "must belong to chat_id")
	}
	chat, err := s.chats.GetChatForUser(ctx, chatID, userID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if err := s.messages.MarkChatRead(ctx, chatID, userID, item.Message.Seq, now); err != nil {
		return err
	}
	payload := map[string]any{"message_id": upToMessageID, "chat_id": chatID, "status": "read", "by": userID, "at": unixMillis(now)}
	for _, member := range chat.Members {
		if member.UserID != userID {
			s.publishStatusToUser(ctx, member.UserID, payload)
		}
	}
	s.publishReadUnreadUpdate(ctx, userID, chatID)
	return nil
}

func (s *MessageService) publishReadUnreadUpdate(ctx context.Context, userID, chatID string) {
	count, err := s.messages.CountUnreadMessagesInChat(ctx, chatID, userID)
	if err != nil {
		return
	}
	devices, err := s.devices.ListActiveDevicesByUser(ctx, userID)
	if err != nil {
		return
	}
	deviceIDs := make([]string, 0, len(devices))
	for _, device := range devices {
		deviceIDs = append(deviceIDs, device.ID)
	}
	payload := map[string]any{"chat_id": chatID, "count": count}
	if s.events != nil {
		_ = s.events.PublishToDevices(ctx, deviceIDs, "unread_update", payload)
		return
	}
	if s.publisher != nil {
		for _, deviceID := range deviceIDs {
			s.publisher.PublishToDevice(deviceID, domain.RealtimeEvent{Type: "unread_update", Payload: payload})
		}
	}
}

func (s *MessageService) publishStatusToUser(ctx context.Context, userID string, payload map[string]any) {
	devices, err := s.devices.ListActiveDevicesByUser(ctx, userID)
	if err != nil {
		return
	}
	deviceIDs := make([]string, 0, len(devices))
	for _, device := range devices {
		deviceIDs = append(deviceIDs, device.ID)
	}
	if s.events != nil {
		_ = s.events.PublishToDevices(ctx, deviceIDs, "status_update", payload)
		return
	}
	if s.publisher != nil {
		for _, deviceID := range deviceIDs {
			s.publisher.PublishToDevice(deviceID, domain.RealtimeEvent{Type: "status_update", Payload: payload})
		}
	}
}
