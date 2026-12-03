package api

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"amini/internal/domain"
	"amini/internal/store"
)

const (
	maxMessagePayloadBytes     = 32 * 1024
	maxEncryptionMetadataBytes = 8 * 1024
	maxClientMessageIDLength   = 128
	maxContentTypeLength       = 64
	maxKeyEnvelopeBytes        = 8 * 1024
)

type sendMessageRequest struct {
	ChatID          string                      `json:"chat_id"`
	ClientMessageID string                      `json:"client_message_id"`
	ContentType     string                      `json:"content_type"`
	Payload         string                      `json:"payload"`
	Encryption      json.RawMessage             `json:"encryption"`
	KeyEnvelopes    []domain.MessageKeyEnvelope `json:"key_envelopes"`
}

type chatSyncResponse struct {
	ChatID    string           `json:"chat_id"`
	AfterSeq  int64            `json:"after_seq"`
	LatestSeq int64            `json:"latest_seq"`
	HasMore   bool             `json:"has_more"`
	Messages  []domain.Message `json:"messages"`
}

func normalizeSendMessageRequest(request sendMessageRequest) (store.CreateMessageInput, error) {
	if err := validateUUID(request.ChatID, "chat_id"); err != nil {
		return store.CreateMessageInput{}, err
	}

	var clientMessageID *string
	request.ClientMessageID = strings.TrimSpace(request.ClientMessageID)
	if request.ClientMessageID != "" {
		if len(request.ClientMessageID) > maxClientMessageIDLength {
			return store.CreateMessageInput{}, newValidationError("client_message_id must contain at most %d characters", maxClientMessageIDLength)
		}
		clientMessageID = &request.ClientMessageID
	}

	request.ContentType = strings.TrimSpace(request.ContentType)
	if request.ContentType == "" {
		request.ContentType = "text"
	}
	if len(request.ContentType) > maxContentTypeLength {
		return store.CreateMessageInput{}, newValidationError("content_type must contain at most %d characters", maxContentTypeLength)
	}

	if request.Payload == "" {
		return store.CreateMessageInput{}, newValidationError("payload is required")
	}
	if len(request.Payload) > maxMessagePayloadBytes {
		return store.CreateMessageInput{}, newValidationError("payload must contain at most %d bytes", maxMessagePayloadBytes)
	}

	if len(request.Encryption) > maxEncryptionMetadataBytes {
		return store.CreateMessageInput{}, newValidationError("encryption metadata must contain at most %d bytes", maxEncryptionMetadataBytes)
	}
	if len(bytes.TrimSpace(request.Encryption)) > 0 {
		var encryptionMetadata map[string]any
		if err := json.Unmarshal(request.Encryption, &encryptionMetadata); err != nil || encryptionMetadata == nil {
			return store.CreateMessageInput{}, newValidationError("encryption must be a JSON object")
		}
	}

	if len(request.KeyEnvelopes) > 200 {
		return store.CreateMessageInput{}, newValidationError("key_envelopes must contain at most 200 items")
	}
	seenEnvelopeUsers := make(map[string]struct{}, len(request.KeyEnvelopes))
	for i := range request.KeyEnvelopes {
		envelope := &request.KeyEnvelopes[i]
		if err := validateUUID(envelope.UserID, "key_envelopes.user_id"); err != nil {
			return store.CreateMessageInput{}, err
		}
		if _, exists := seenEnvelopeUsers[envelope.UserID]; exists {
			return store.CreateMessageInput{}, newValidationError("key_envelopes must not contain duplicate user_id values")
		}
		seenEnvelopeUsers[envelope.UserID] = struct{}{}
		if strings.TrimSpace(envelope.EncryptedKey) == "" {
			return store.CreateMessageInput{}, newValidationError("key_envelopes.encrypted_key is required")
		}
		if len(envelope.EncryptedKey) > maxKeyEnvelopeBytes {
			return store.CreateMessageInput{}, newValidationError("key_envelopes.encrypted_key is too long")
		}
		envelope.Algorithm = strings.TrimSpace(envelope.Algorithm)
		if envelope.Algorithm == "" {
			return store.CreateMessageInput{}, newValidationError("key_envelopes.algorithm is required")
		}
		if len(envelope.Algorithm) > 128 {
			return store.CreateMessageInput{}, newValidationError("key_envelopes.algorithm is too long")
		}
	}

	return store.CreateMessageInput{
		ChatID:          request.ChatID,
		ClientMessageID: clientMessageID,
		ContentType:     request.ContentType,
		Payload:         request.Payload,
		Encryption:      request.Encryption,
		KeyEnvelopes:    request.KeyEnvelopes,
	}, nil
}

func (s *Server) createChatMessage(ctx context.Context, senderID string, request sendMessageRequest) (domain.Message, bool, error) {
	input, err := normalizeSendMessageRequest(request)
	if err != nil {
		return domain.Message{}, false, err
	}
	input.SenderID = senderID

	if len(input.KeyEnvelopes) > 0 {
		members, err := s.store.ListChatMembers(ctx, input.ChatID)
		if err != nil {
			return domain.Message{}, false, err
		}
		memberIDs := make(map[string]struct{}, len(members))
		for _, member := range members {
			memberIDs[member.UserID] = struct{}{}
		}
		for _, envelope := range input.KeyEnvelopes {
			if _, ok := memberIDs[envelope.UserID]; !ok {
				return domain.Message{}, false, newValidationError("key envelope user must be a chat member")
			}
		}
	}

	message, created, err := s.store.CreateMessage(ctx, input)
	if err != nil {
		return domain.Message{}, false, err
	}
	return message, created, nil
}

func (s *Server) buildChatSync(ctx context.Context, chatID, userID string, afterSeq int64, limit int) (chatSyncResponse, error) {
	if _, err := s.store.GetChatForUser(ctx, chatID, userID); err != nil {
		return chatSyncResponse{}, err
	}
	messages, err := s.store.ListMessagesAfter(ctx, chatID, userID, afterSeq, limit)
	if err != nil {
		return chatSyncResponse{}, err
	}
	latestSeq, err := s.store.LatestSeq(ctx, chatID)
	if err != nil {
		return chatSyncResponse{}, err
	}

	hasMore := false
	if len(messages) == limit && len(messages) > 0 {
		hasMore = messages[len(messages)-1].Seq < latestSeq
	}
	return chatSyncResponse{
		ChatID:    chatID,
		AfterSeq:  afterSeq,
		LatestSeq: latestSeq,
		HasMore:   hasMore,
		Messages:  messages,
	}, nil
}
