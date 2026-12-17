package httpapi

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"amini/internal/domain"

	"github.com/google/uuid"
)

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

	var beforeAt *time.Time
	beforeID := ""
	if raw := strings.TrimSpace(query.Get("before")); raw != "" {
		parsedTime, parsedID, err := parseBeforeCursor(raw)
		if err != nil {
			writeValidationFailure(w, r, domain.NewValidationError("before", "must be Unix milliseconds or a valid opaque cursor"))
			return
		}
		beforeAt = &parsedTime
		beforeID = parsedID
	}
	var createdFrom, createdUntil *time.Time
	if raw := query.Get("from"); raw != "" {
		parsed, err := parseUnixMillisQuery(raw)
		if err != nil {
			writeValidationFailure(w, r, domain.NewValidationError("from", "must be Unix milliseconds UTC"))
			return
		}
		createdFrom = &parsed
	}
	if raw := query.Get("until"); raw != "" {
		parsed, err := parseUnixMillisQuery(raw)
		if err != nil {
			writeValidationFailure(w, r, domain.NewValidationError("until", "must be Unix milliseconds UTC"))
			return
		}
		exclusive := parsed.Add(time.Millisecond)
		createdUntil = &exclusive
	}
	if senderID := query.Get("sender_id"); senderID != "" {
		if _, err := uuid.Parse(senderID); err != nil {
			writeValidationFailure(w, r, domain.NewValidationError("sender_id", "must be a valid UUID"))
			return
		}
	}
	messageType := query.Get("type")
	if messageType != "" && messageType != "text" && messageType != "file" {
		writeValidationFailure(w, r, domain.NewValidationError("type", "must be text or file"))
		return
	}

	authContext := currentAuth(r)
	items, err := s.messages.History(r.Context(), domain.MessageHistoryFilter{
		ChatID: chatID, UserID: authContext.User.ID, DeviceID: authContext.Device.ID,
		BeforeCreatedAt: beforeAt, BeforeID: beforeID, Limit: limit + 1,
		SenderID: query.Get("sender_id"), Type: messageType, CreatedFrom: createdFrom, CreatedUntil: createdUntil,
	})
	if err != nil {
		s.writeMessageError(w, r, err, "list message history")
		return
	}

	nextCursor := ""
	if len(items) > limit {
		items = items[:limit]
		oldest := items[len(items)-1]
		nextCursor = encodeBeforeCursor(oldest.Message.CreatedAt, oldest.Message.ID)
	}
	for left, right := 0, len(items)-1; left < right; left, right = left+1, right-1 {
		items[left], items[right] = items[right], items[left]
	}
	responses := make([]map[string]any, 0, len(items))
	for _, item := range items {
		responses = append(responses, toMessageResponse(item))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": responses, "next_cursor": nextCursor})
}

func parseBeforeCursor(raw string) (time.Time, string, error) {
	if millis, err := strconv.ParseInt(raw, 10, 64); err == nil && millis >= 0 {
		return time.UnixMilli(millis).UTC(), "ffffffff-ffff-ffff-ffff-ffffffffffff", nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return time.Time{}, "", err
	}
	if rest, found := strings.CutPrefix(string(decoded), "2:"); found {
		parts := strings.SplitN(rest, ":", 2)
		if len(parts) != 2 {
			return time.Time{}, "", strconv.ErrSyntax
		}
		micros, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil || micros < 0 {
			return time.Time{}, "", strconv.ErrSyntax
		}
		if _, err := uuid.Parse(parts[1]); err != nil {
			return time.Time{}, "", err
		}
		return time.UnixMicro(micros).UTC(), parts[1], nil
	}
	parts := strings.SplitN(string(decoded), ":", 2)
	if len(parts) != 2 {
		return time.Time{}, "", strconv.ErrSyntax
	}
	millis, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || millis < 0 {
		return time.Time{}, "", strconv.ErrSyntax
	}
	if _, err := uuid.Parse(parts[1]); err != nil {
		return time.Time{}, "", err
	}
	return time.UnixMilli(millis).UTC(), parts[1], nil
}

func encodeBeforeCursor(createdAt time.Time, messageID string) string {
	return base64.RawURLEncoding.EncodeToString([]byte("2:" + strconv.FormatInt(createdAt.UTC().UnixMicro(), 10) + ":" + messageID))
}

func parseUnixMillisQuery(raw string) (time.Time, error) {
	millis, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || millis < 0 {
		return time.Time{}, strconv.ErrSyntax
	}
	return time.UnixMilli(millis).UTC(), nil
}

func toMessageResponse(item domain.DeviceMessage) map[string]any {
	response := map[string]any{
		"id":               item.Message.ID,
		"chat_id":          item.Message.ChatID,
		"sender_id":        item.Message.SenderID,
		"sender_device_id": item.Message.SenderDeviceID,
		"client_msg_id":    item.Message.ClientMsgID,
		"seq":              item.Message.Seq,
		"type":             item.Message.Type,
		"mentions":         item.Message.Mentions,
		"created_at":       unixMillisHTTP(item.Message.CreatedAt),
		"available":        item.Key != nil,
		"status":           string(item.Status),
	}
	if item.Key != nil {
		response["data"] = item.Message.Data
		response["iv"] = item.Message.IV
		response["key"] = item.Key.Key
	}
	return response
}

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	authContext := currentAuth(r)
	sinceSeq := int64(0)
	if raw := r.URL.Query().Get("since_seq"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 {
			writeValidationFailure(w, r, domain.NewValidationError("since_seq", "must be a non-negative integer"))
			return
		}
		sinceSeq = parsed
	}
	limit := 200
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 500 {
			writeValidationFailure(w, r, domain.NewValidationError("limit", "must be an integer between 1 and 500"))
			return
		}
		limit = parsed
	}
	events, err := s.sync.EventsSince(r.Context(), authContext.Device.ID, sinceSeq, limit+1)
	if err != nil {
		writeInternalError(w, r, s.logger, "list sync events", err)
		return
	}
	hasMore := len(events) > limit
	if hasMore {
		events = events[:limit]
	}
	lastSeq := sinceSeq
	items := make([]map[string]any, 0, len(events))
	for _, event := range events {
		lastSeq = event.Seq
		items = append(items, map[string]any{
			"seq":     event.Seq,
			"type":    event.EventType,
			"payload": event.Payload,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": items, "last_seq": lastSeq, "has_more": hasMore})
}

func (s *Server) writeMessageError(w http.ResponseWriter, r *http.Request, err error, operation string) {
	switch {
	case writeValidationError(w, r, err):
	case errors.Is(err, domain.ErrMessageTooLong):
		writeError(w, r, http.StatusRequestEntityTooLarge, "MESSAGE_TOO_LONG", "encrypted message exceeds the server envelope limit")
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
