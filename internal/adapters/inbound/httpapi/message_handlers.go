package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"amini/internal/application"
	"amini/internal/domain"

	"github.com/google/uuid"
)

type messageKeyRequest struct {
	DeviceID   string `json:"device_id"`
	WrappedKey string `json:"wrapped_key"`
	Algorithm  string `json:"algorithm"`
}

type sendMessageRequest struct {
	ChatID      string              `json:"chat_id"`
	To          string              `json:"to"`
	ClientMsgID string              `json:"client_msg_id"`
	Type        string              `json:"type"`
	Ciphertext  string              `json:"ciphertext"`
	IV          string              `json:"iv"`
	Keys        []messageKeyRequest `json:"keys"`
	Mentions    []string            `json:"mentions"`
}

type messageResponse struct {
	ID             string             `json:"id"`
	ChatID         string             `json:"chat_id"`
	SenderID       string             `json:"sender_id"`
	SenderDeviceID string             `json:"sender_device_id"`
	ClientMsgID    string             `json:"client_msg_id"`
	ChatSeq        int64              `json:"chat_seq"`
	Type           string             `json:"type"`
	Ciphertext     string             `json:"ciphertext,omitempty"`
	IV             string             `json:"iv,omitempty"`
	Key            *messageKeyRequest `json:"key,omitempty"`
	Mentions       json.RawMessage    `json:"mentions"`
	CreatedAt      time.Time          `json:"created_at"`
	Available      bool               `json:"available"`
	Status         string             `json:"status,omitempty"`
}

func (s *Server) handleSendMessage(w http.ResponseWriter, r *http.Request) {
	var request sendMessageRequest
	if err := decodeJSON(w, r, &request, s.config.MaxJSONBodyBytes); err != nil {
		writeDecodeError(w, r, err)
		return
	}
	if request.ChatID == "" {
		request.ChatID = r.PathValue("chatID")
	}
	authContext := currentAuth(r)
	result, err := s.messages.SendMessage(r.Context(), application.SendMessageInput{
		UserID: authContext.User.ID, DeviceID: authContext.Device.ID, ChatID: request.ChatID, ToUserID: request.To,
		ClientMsgID: request.ClientMsgID, Type: request.Type, Ciphertext: request.Ciphertext, IV: request.IV,
		Keys: toKeyInputs(request.Keys), Mentions: request.Mentions, ChatResolver: s.chats, Security: securityContext(r, s.config.TrustProxyHeaders),
	})
	if err != nil {
		s.writeMessageError(w, r, err, "send message")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"message_id":  result.Stored.Message.ID,
		"chat_id":     result.Stored.Message.ChatID,
		"chat_seq":    result.Stored.Message.ChatSeq,
		"status":      "sent",
		"duplicate":   result.Duplicate,
		"received_at": result.Stored.Message.CreatedAt,
	})
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	chatID := strings.TrimSpace(query.Get("chat_id"))
	if chatID == "" && strings.TrimSpace(query.Get("to")) != "" {
		chat, err := s.chats.GetDirectChat(r.Context(), currentAuth(r).User.ID, strings.TrimSpace(query.Get("to")))
		if err != nil {
			s.writeMessageError(w, r, err, "resolve direct chat history")
			return
		}
		chatID = chat.Chat.ID
	}
	if chatID == "" {
		writeValidationFailure(w, r, domain.NewValidationError("chat_id", "is required"))
		return
	}
	limit := 50
	if raw := query.Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 200 {
			writeValidationFailure(w, r, domain.NewValidationError("limit", "must be an integer between 1 and 200"))
			return
		}
		limit = parsed
	}
	afterSeq := int64(0)
	if raw := query.Get("cursor"); raw != "" {
		parsed, err := parseHistoryCursor(raw)
		if err != nil {
			writeValidationFailure(w, r, domain.NewValidationError("cursor", "is invalid"))
			return
		}
		afterSeq = parsed
	}
	var createdFrom, createdUntil *time.Time
	if raw := query.Get("from"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeValidationFailure(w, r, domain.NewValidationError("from", "must be RFC3339 time"))
			return
		}
		createdFrom = &parsed
	}
	if raw := query.Get("until"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeValidationFailure(w, r, domain.NewValidationError("until", "must be RFC3339 time"))
			return
		}
		createdUntil = &parsed
	}
	if senderID := query.Get("sender_id"); senderID != "" {
		if err := validateUUIDForHTTP(senderID); err != nil {
			writeValidationFailure(w, r, err)
			return
		}
	}
	messageType := query.Get("type")
	if messageType != "" && messageType != "text" {
		writeValidationFailure(w, r, domain.NewValidationError("type", "must be text"))
		return
	}

	authContext := currentAuth(r)
	items, err := s.messages.History(r.Context(), domain.MessageHistoryFilter{
		ChatID: chatID, UserID: authContext.User.ID, DeviceID: authContext.Device.ID, AfterSeq: afterSeq, Limit: limit + 1,
		SenderID: query.Get("sender_id"), Type: messageType, CreatedFrom: createdFrom, CreatedUntil: createdUntil,
	})
	if err != nil {
		s.writeMessageError(w, r, err, "list message history")
		return
	}
	nextCursor := ""
	if len(items) > limit {
		nextCursor = base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(items[limit-1].Message.ChatSeq, 10)))
		items = items[:limit]
	}
	responses := make([]messageResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, toMessageResponse(item))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": responses, "next_cursor": nextCursor})
}

func parseHistoryCursor(raw string) (int64, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return 0, err
	}
	parsed, err := strconv.ParseInt(string(decoded), 10, 64)
	if err != nil || parsed < 0 {
		return 0, strconv.ErrSyntax
	}
	return parsed, nil
}

func validateUUIDForHTTP(value string) *domain.ValidationError {
	if _, err := uuid.Parse(value); err != nil {
		return domain.NewValidationError("sender_id", "must be a valid UUID")
	}
	return nil
}

func toKeyInputs(keys []messageKeyRequest) []domain.MessageKeyInput {
	inputs := make([]domain.MessageKeyInput, 0, len(keys))
	for _, key := range keys {
		inputs = append(inputs, domain.MessageKeyInput{DeviceID: strings.TrimSpace(key.DeviceID), WrappedKey: strings.TrimSpace(key.WrappedKey), Algorithm: strings.TrimSpace(key.Algorithm)})
	}
	return inputs
}

func toMessageResponse(item domain.DeviceMessage) messageResponse {
	response := messageResponse{
		ID: item.Message.ID, ChatID: item.Message.ChatID, SenderID: item.Message.SenderID, SenderDeviceID: item.Message.SenderDeviceID,
		ClientMsgID: item.Message.ClientMsgID, ChatSeq: item.Message.ChatSeq, Type: item.Message.Type, Mentions: item.Message.Mentions,
		CreatedAt: item.Message.CreatedAt, Available: item.Key != nil,
	}
	if item.Key != nil {
		response.Ciphertext = item.Message.Ciphertext
		response.IV = item.Message.IV
		response.Key = &messageKeyRequest{DeviceID: item.Key.DeviceID, WrappedKey: item.Key.WrappedKey, Algorithm: item.Key.Algorithm}
	}
	if item.Status != nil {
		response.Status = string(item.Status.Status)
	}
	return response
}

func (s *Server) writeMessageError(w http.ResponseWriter, r *http.Request, err error, operation string) {
	switch {
	case writeValidationError(w, r, err):
	case errors.Is(err, domain.ErrKeyMismatch):
		writeError(w, r, http.StatusUnprocessableEntity, "KEY_MISMATCH", "key envelopes do not match active participant devices")
	case errors.Is(err, domain.ErrConflict):
		writeError(w, r, http.StatusConflict, "CONFLICT", "client_msg_id was already used with different content")
	case errors.Is(err, domain.ErrAccessDenied):
		writeError(w, r, http.StatusForbidden, "ACCESS_DENIED", "operation is not allowed")
	case errors.Is(err, domain.ErrUserNotFound), errors.Is(err, domain.ErrChatNotFound), errors.Is(err, domain.ErrNotChatMember), errors.Is(err, domain.ErrMessageNotFound):
		writeError(w, r, http.StatusNotFound, "RESOURCE_NOT_FOUND", "requested resource was not found")
	default:
		writeInternalError(w, r, s.logger, operation, err)
	}
}
