package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"unicode/utf8"

	"amini/internal/domain"
)

const (
	maxMessagePayloadBytes     = 32 * 1024
	maxEncryptionMetadataBytes = 8 * 1024
	maxClientMessageIDLength   = 128
	maxContentTypeLength       = 64
	maxKeyEnvelopeBytes        = 8 * 1024
)

type MessageService struct {
	chats    domain.ChatRepository
	messages domain.MessageRepository
	realtime domain.RealtimePublisher
	presence domain.PresenceProvider
	logger   *slog.Logger
}

type SendMessageInput struct {
	ChatID          string
	ClientMessageID string
	ContentType     string
	Payload         string
	Encryption      json.RawMessage
	KeyEnvelopes    []domain.MessageKeyEnvelope
}

type SendMessageResult struct {
	Message domain.Message
	Created bool
}

type MessagePage struct {
	Messages  []domain.Message
	BeforeSeq int64
	Limit     int
	HasMore   bool
}

type ChatSync struct {
	ChatID    string           `json:"chat_id"`
	AfterSeq  int64            `json:"after_seq"`
	LatestSeq int64            `json:"latest_seq"`
	HasMore   bool             `json:"has_more"`
	Messages  []domain.Message `json:"messages"`
}

type DirectHistory struct {
	Chat      *domain.Chat
	Messages  []domain.Message
	BeforeSeq int64
	Limit     int
	HasMore   bool
}

func NewMessageService(chats domain.ChatRepository, messages domain.MessageRepository, realtime domain.RealtimePublisher, presence domain.PresenceProvider, logger *slog.Logger) *MessageService {
	return &MessageService{
		chats:    chats,
		messages: messages,
		realtime: realtime,
		presence: presence,
		logger:   logger,
	}
}

func (s *MessageService) SendMessage(ctx context.Context, senderID string, input SendMessageInput) (SendMessageResult, error) {
	createInput, err := normalizeSendMessageInput(input)
	if err != nil {
		return SendMessageResult{}, err
	}
	createInput.SenderID = senderID

	if len(createInput.KeyEnvelopes) > 0 {
		members, err := s.chats.ListChatMembers(ctx, createInput.ChatID)
		if err != nil {
			return SendMessageResult{}, err
		}
		memberIDs := make(map[string]struct{}, len(members))
		for _, member := range members {
			memberIDs[member.UserID] = struct{}{}
		}
		for _, envelope := range createInput.KeyEnvelopes {
			if _, ok := memberIDs[envelope.UserID]; !ok {
				return SendMessageResult{}, domain.NewValidationError("key_envelopes", "key envelope user must be a chat member")
			}
		}
	}

	message, created, err := s.messages.CreateMessage(ctx, createInput)
	if err != nil {
		return SendMessageResult{}, err
	}
	return SendMessageResult{Message: message, Created: created}, nil
}

func (s *MessageService) ListMessagesBefore(ctx context.Context, chatID, userID string, beforeSeq int64, limit int) (MessagePage, error) {
	if err := ValidateUUID(chatID, "chat_id"); err != nil {
		return MessagePage{}, err
	}
	if beforeSeq < 0 {
		return MessagePage{}, domain.NewValidationError("before_seq", "before_seq must be a non-negative integer")
	}
	if limit <= 0 {
		return MessagePage{}, domain.NewValidationError("limit", "limit must be a positive integer")
	}

	messages, err := s.messages.ListMessagesBefore(ctx, chatID, userID, beforeSeq, limit+1)
	if err != nil {
		return MessagePage{}, err
	}
	hasMore := len(messages) > limit
	if hasMore {
		messages = messages[len(messages)-limit:]
	}
	return MessagePage{
		Messages:  messages,
		BeforeSeq: beforeSeq,
		Limit:     limit,
		HasMore:   hasMore,
	}, nil
}

func (s *MessageService) SyncChat(ctx context.Context, chatID, userID string, afterSeq int64, limit int) (ChatSync, error) {
	if err := ValidateUUID(chatID, "chat_id"); err != nil {
		return ChatSync{}, err
	}
	if afterSeq < 0 {
		return ChatSync{}, domain.NewValidationError("after_seq", "after_seq must be non-negative")
	}
	if limit <= 0 || limit > 500 {
		return ChatSync{}, domain.NewValidationError("limit", "limit must be between 1 and 500")
	}

	if _, err := s.chats.GetChatForUser(ctx, chatID, userID); err != nil {
		return ChatSync{}, err
	}
	messages, err := s.messages.ListMessagesAfter(ctx, chatID, userID, afterSeq, limit)
	if err != nil {
		return ChatSync{}, err
	}
	latestSeq, err := s.messages.LatestSeq(ctx, chatID)
	if err != nil {
		return ChatSync{}, err
	}

	lastReturnedSeq := afterSeq
	if len(messages) > 0 {
		lastReturnedSeq = messages[len(messages)-1].Seq
	}
	hasMore := lastReturnedSeq < latestSeq
	return ChatSync{
		ChatID:    chatID,
		AfterSeq:  afterSeq,
		LatestSeq: latestSeq,
		HasMore:   hasMore,
		Messages:  messages,
	}, nil
}

func (s *MessageService) DirectHistory(ctx context.Context, userID, otherUserID string, beforeSeq int64, limit int) (DirectHistory, error) {
	if err := ValidateUUID(otherUserID, "to"); err != nil {
		return DirectHistory{}, err
	}

	result := DirectHistory{
		Messages:  make([]domain.Message, 0),
		BeforeSeq: beforeSeq,
		Limit:     limit,
	}
	chat, err := s.chats.GetDirectChat(ctx, userID, otherUserID)
	if err != nil {
		if errors.Is(err, domain.ErrChatNotFound) || errors.Is(err, domain.ErrNotChatMember) {
			return result, nil
		}
		return result, err
	}
	result.Chat = &chat

	page, err := s.ListMessagesBefore(ctx, chat.ID, userID, beforeSeq, limit)
	if err != nil {
		return DirectHistory{}, err
	}
	result.Messages = page.Messages
	result.HasMore = page.HasMore
	return result, nil
}

func (s *MessageService) UpdateMessageStatus(ctx context.Context, messageID, userID, status string) (domain.MessageReceipt, error) {
	if err := ValidateUUID(messageID, "message_id"); err != nil {
		return domain.MessageReceipt{}, err
	}
	if status != domain.MessageStatusDelivered && status != domain.MessageStatusRead {
		return domain.MessageReceipt{}, domain.NewValidationError("status", "status must be delivered or read")
	}

	receipt, err := s.messages.UpsertReceipt(ctx, messageID, userID, status)
	if err != nil {
		return domain.MessageReceipt{}, err
	}
	message, err := s.messages.GetMessage(ctx, messageID)
	if err != nil {
		return domain.MessageReceipt{}, err
	}
	s.publishReceiptUpdate(ctx, message.ChatID, receipt)
	return receipt, nil
}

func (s *MessageService) MarkPendingMessagesDelivered(ctx context.Context, userID string) {
	messages, err := s.messages.ListMessagesPendingDelivery(ctx, userID, 500)
	if err != nil {
		s.logger.Error("list pending deliveries", slog.String("user_id", userID), slog.Any("error", err))
		return
	}
	for _, message := range messages {
		if !s.presence.IsUserOnline(userID) {
			return
		}
		receipt, err := s.messages.UpsertReceipt(ctx, message.ID, userID, domain.MessageStatusDelivered)
		if err != nil {
			s.logger.Error("mark pending message delivered", slog.String("message_id", message.ID), slog.String("user_id", userID), slog.Any("error", err))
			continue
		}
		if receipt.Status == domain.MessageStatusDelivered {
			s.publishReceiptUpdate(ctx, message.ChatID, receipt)
		}
	}
}

func normalizeSendMessageInput(input SendMessageInput) (domain.CreateMessageInput, error) {
	input.ChatID = strings.TrimSpace(input.ChatID)
	if err := ValidateUUID(input.ChatID, "chat_id"); err != nil {
		return domain.CreateMessageInput{}, err
	}

	var clientMessageID *string
	input.ClientMessageID = strings.TrimSpace(input.ClientMessageID)
	if input.ClientMessageID != "" {
		if utf8.RuneCountInString(input.ClientMessageID) > maxClientMessageIDLength {
			return domain.CreateMessageInput{}, domain.NewValidationError("client_message_id", "client_message_id must contain at most %d characters", maxClientMessageIDLength)
		}
		clientMessageID = &input.ClientMessageID
	}

	input.ContentType = strings.TrimSpace(input.ContentType)
	if input.ContentType == "" {
		input.ContentType = "text"
	}
	if len(input.ContentType) > maxContentTypeLength {
		return domain.CreateMessageInput{}, domain.NewValidationError("content_type", "content_type must contain at most %d characters", maxContentTypeLength)
	}

	if input.Payload == "" {
		return domain.CreateMessageInput{}, domain.NewValidationError("payload", "payload is required")
	}
	if len(input.Payload) > maxMessagePayloadBytes {
		return domain.CreateMessageInput{}, domain.NewValidationError("payload", "payload must contain at most %d bytes", maxMessagePayloadBytes)
	}

	if len(input.Encryption) > maxEncryptionMetadataBytes {
		return domain.CreateMessageInput{}, domain.NewValidationError("encryption", "encryption metadata must contain at most %d bytes", maxEncryptionMetadataBytes)
	}
	if len(bytes.TrimSpace(input.Encryption)) > 0 {
		var encryptionMetadata map[string]any
		if err := json.Unmarshal(input.Encryption, &encryptionMetadata); err != nil || encryptionMetadata == nil {
			return domain.CreateMessageInput{}, domain.NewValidationError("encryption", "encryption must be a JSON object")
		}
	}

	if len(input.KeyEnvelopes) > 200 {
		return domain.CreateMessageInput{}, domain.NewValidationError("key_envelopes", "key_envelopes must contain at most 200 items")
	}
	seenEnvelopeUsers := make(map[string]struct{}, len(input.KeyEnvelopes))
	for i := range input.KeyEnvelopes {
		envelope := &input.KeyEnvelopes[i]
		if err := ValidateUUID(envelope.UserID, "key_envelopes.user_id"); err != nil {
			return domain.CreateMessageInput{}, err
		}
		if _, exists := seenEnvelopeUsers[envelope.UserID]; exists {
			return domain.CreateMessageInput{}, domain.NewValidationError("key_envelopes", "key_envelopes must not contain duplicate user_id values")
		}
		seenEnvelopeUsers[envelope.UserID] = struct{}{}
		if strings.TrimSpace(envelope.EncryptedKey) == "" {
			return domain.CreateMessageInput{}, domain.NewValidationError("key_envelopes", "key_envelopes.encrypted_key is required")
		}
		if len(envelope.EncryptedKey) > maxKeyEnvelopeBytes {
			return domain.CreateMessageInput{}, domain.NewValidationError("key_envelopes", "key_envelopes.encrypted_key is too long")
		}
		envelope.Algorithm = strings.TrimSpace(envelope.Algorithm)
		if envelope.Algorithm == "" {
			return domain.CreateMessageInput{}, domain.NewValidationError("key_envelopes", "key_envelopes.algorithm is required")
		}
		if len(envelope.Algorithm) > 128 {
			return domain.CreateMessageInput{}, domain.NewValidationError("key_envelopes", "key_envelopes.algorithm is too long")
		}
	}

	return domain.CreateMessageInput{
		ChatID:          input.ChatID,
		ClientMessageID: clientMessageID,
		ContentType:     input.ContentType,
		Payload:         input.Payload,
		Encryption:      input.Encryption,
		KeyEnvelopes:    input.KeyEnvelopes,
	}, nil
}

func (s *MessageService) PublishNewMessage(ctx context.Context, message domain.Message, excludeSessionID string) {
	members, err := s.chats.ListChatMembers(ctx, message.ChatID)
	if err != nil {
		s.logger.Error("list chat members for message broadcast", slog.Any("error", err))
		return
	}
	memberIDs := make([]string, 0, len(members))
	for _, member := range members {
		memberIDs = append(memberIDs, member.UserID)
	}

	deliveredUserIDs := s.realtime.PublishMessage(message, memberIDs, excludeSessionID)
	delivered := make(map[string]struct{}, len(deliveredUserIDs))
	for _, userID := range deliveredUserIDs {
		delivered[userID] = struct{}{}
	}

	for _, receipt := range message.Receipts {
		if receipt.UserID == message.SenderID {
			continue
		}
		if _, online := delivered[receipt.UserID]; !online {
			continue
		}
		updatedReceipt, err := s.messages.UpsertReceipt(ctx, message.ID, receipt.UserID, domain.MessageStatusDelivered)
		if err != nil {
			s.logger.Error("mark message delivered", slog.String("message_id", message.ID), slog.String("user_id", receipt.UserID), slog.Any("error", err))
			continue
		}
		if updatedReceipt.Status == domain.MessageStatusDelivered {
			s.publishReceiptUpdate(ctx, message.ChatID, updatedReceipt)
		}
	}
}

func (s *MessageService) publishReceiptUpdate(ctx context.Context, chatID string, receipt domain.MessageReceipt) {
	members, err := s.chats.ListChatMembers(ctx, chatID)
	if err != nil {
		s.logger.Error("list chat members for receipt broadcast", slog.Any("error", err))
		return
	}
	memberIDs := make([]string, 0, len(members))
	for _, member := range members {
		memberIDs = append(memberIDs, member.UserID)
	}
	s.realtime.PublishReceiptUpdate(chatID, receipt, memberIDs)
}
