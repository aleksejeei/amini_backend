package websocket

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"amini/internal/adapters/inbound/origin"
	"amini/internal/application"
	"amini/internal/domain"

	gorillawebsocket "github.com/gorilla/websocket"
)

type Handler struct {
	origins         origin.Policy
	maxMessageBytes int64
	auth            *application.AuthService
	users           *application.UserService
	messages        *application.MessageService
	hub             *Hub
	logger          *slog.Logger
}

func NewHandler(
	origins origin.Policy,
	maxMessageBytes int64,
	auth *application.AuthService,
	users *application.UserService,
	messages *application.MessageService,
	hub *Hub,
	logger *slog.Logger,
) *Handler {
	return &Handler{
		origins:         origins,
		maxMessageBytes: maxMessageBytes,
		auth:            auth,
		users:           users,
		messages:        messages,
		hub:             hub,
		logger:          logger,
	}
}

func (h *Handler) Close() {
	h.hub.CloseAll()
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		token = bearerToken(r)
	}
	if token == "" {
		writeHTTPError(w, http.StatusUnauthorized, "missing_token", "token query parameter or Authorization Bearer token is required")
		return
	}
	user, err := h.auth.AuthenticateToken(r.Context(), token)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrTokenUserNotFound):
			writeHTTPError(w, http.StatusUnauthorized, "invalid_token", "token user no longer exists")
		case errors.Is(err, domain.ErrInvalidToken):
			writeHTTPError(w, http.StatusUnauthorized, "invalid_token", "token is invalid or expired")
		default:
			h.logger.Error("load websocket user", slog.Any("error", err))
			writeHTTPError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		}
		return
	}

	upgrader := gorillawebsocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		CheckOrigin: func(r *http.Request) bool {
			originHeader := r.Header.Get("Origin")
			return originHeader == "" || h.origins.Allows(originHeader)
		},
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	client := newWSClient(conn, user)
	firstConnection, onlineUserIDs := h.hub.Add(client)
	go client.writePump()

	client.enqueue(newWSOutbound(wsEventOnlineList, "", map[string]any{
		"user_ids": onlineUserIDs,
	}))
	if firstConnection {
		h.hub.BroadcastAll(newWSOutbound(wsEventPresence, "", map[string]any{
			"user_id": user.ID,
			"online":  true,
			"at":      time.Now().UTC(),
		}), client.sessionID)
	}

	go h.readPump(client)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		h.messages.MarkPendingMessagesDelivered(ctx, user.ID)
	}()
}

func bearerToken(r *http.Request) string {
	header := r.Header.Get("Authorization")
	if header == "" {
		return ""
	}
	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return strings.TrimSpace(parts[1])
}

func (h *Handler) readPump(client *wsClient) {
	defer func() {
		lastConnection := h.hub.Remove(client)
		client.close()
		if lastConnection {
			h.hub.BroadcastAll(newWSOutbound(wsEventPresence, "", map[string]any{
				"user_id": client.user.ID,
				"online":  false,
				"at":      time.Now().UTC(),
			}), "")
		}
	}()

	client.conn.SetReadLimit(h.maxMessageBytes)
	_ = client.conn.SetReadDeadline(time.Now().Add(wsPongWait))
	client.conn.SetPongHandler(func(string) error {
		return client.conn.SetReadDeadline(time.Now().Add(wsPongWait))
	})

	for {
		var envelope wsInboundEnvelope
		if err := client.conn.ReadJSON(&envelope); err != nil {
			return
		}
		envelope.Type = strings.TrimSpace(envelope.Type)
		if envelope.Type == "" {
			h.writeWSError(client, envelope.RequestID, "invalid_event", "event type is required")
			continue
		}
		h.handleWSInbound(client, envelope)
	}
}

func (h *Handler) handleWSInbound(client *wsClient, envelope wsInboundEnvelope) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	switch envelope.Type {
	case wsEventPing:
		client.enqueue(newWSOutbound(wsEventPong, envelope.RequestID, nil))
	case wsEventMessage:
		h.handleWSMessage(ctx, client, envelope)
	case wsEventSyncChat:
		h.handleWSSyncChat(ctx, client, envelope)
	case wsEventMessageStatus:
		h.handleWSMessageStatus(ctx, client, envelope)
	case wsEventSetPublicKey:
		h.handleWSSetPublicKey(ctx, client, envelope)
	case wsEventGetPublicKey:
		h.handleWSGetPublicKey(ctx, client, envelope)
	default:
		h.writeWSError(client, envelope.RequestID, "unknown_event", "unknown websocket event type")
	}
}

type sendMessageRequest struct {
	ChatID          string                      `json:"chat_id"`
	ClientMessageID string                      `json:"client_message_id"`
	ContentType     string                      `json:"content_type"`
	Payload         string                      `json:"payload"`
	Encryption      json.RawMessage             `json:"encryption"`
	KeyEnvelopes    []domain.MessageKeyEnvelope `json:"key_envelopes"`
}

func (h *Handler) handleWSMessage(ctx context.Context, client *wsClient, envelope wsInboundEnvelope) {
	var request sendMessageRequest
	if !decodeWSData(client, envelope, &request) {
		return
	}

	result, err := h.messages.SendMessage(ctx, client.user.ID, application.SendMessageInput{
		ChatID:          request.ChatID,
		ClientMessageID: request.ClientMessageID,
		ContentType:     request.ContentType,
		Payload:         request.Payload,
		Encryption:      request.Encryption,
		KeyEnvelopes:    request.KeyEnvelopes,
	})
	if err != nil {
		h.writeWSStoreOrValidationError(client, envelope.RequestID, "create websocket message", err)
		return
	}

	client.enqueue(newWSOutbound(wsEventMessageSaved, envelope.RequestID, map[string]any{
		"message": result.Message,
		"created": result.Created,
	}))
	if result.Created {
		h.messages.PublishNewMessage(ctx, result.Message, client.sessionID)
	}
}

func (h *Handler) handleWSSyncChat(ctx context.Context, client *wsClient, envelope wsInboundEnvelope) {
	var request struct {
		ChatID   string `json:"chat_id"`
		AfterSeq int64  `json:"after_seq"`
		Limit    int    `json:"limit"`
	}
	if !decodeWSData(client, envelope, &request) {
		return
	}
	request.ChatID = strings.TrimSpace(request.ChatID)
	if err := application.ValidateUUID(request.ChatID, "chat_id"); err != nil {
		h.writeWSError(client, envelope.RequestID, "invalid_chat_id", err.Error())
		return
	}
	if request.AfterSeq < 0 {
		h.writeWSError(client, envelope.RequestID, "invalid_sequence", "after_seq must be non-negative")
		return
	}
	if request.Limit == 0 {
		request.Limit = 100
	}
	if request.Limit < 0 || request.Limit > 500 {
		h.writeWSError(client, envelope.RequestID, "invalid_limit", "limit must be between 1 and 500")
		return
	}

	response, err := h.messages.SyncChat(ctx, request.ChatID, client.user.ID, request.AfterSeq, request.Limit)
	if err != nil {
		h.writeWSStoreOrValidationError(client, envelope.RequestID, "sync websocket chat", err)
		return
	}
	client.enqueue(newWSOutbound(wsEventSyncResult, envelope.RequestID, response))
}

func (h *Handler) handleWSMessageStatus(ctx context.Context, client *wsClient, envelope wsInboundEnvelope) {
	var request struct {
		MessageID string `json:"message_id"`
		Status    string `json:"status"`
	}
	if !decodeWSData(client, envelope, &request) {
		return
	}
	if err := application.ValidateUUID(request.MessageID, "message_id"); err != nil {
		h.writeWSError(client, envelope.RequestID, "invalid_message_id", err.Error())
		return
	}
	if request.Status != domain.MessageStatusDelivered && request.Status != domain.MessageStatusRead {
		h.writeWSError(client, envelope.RequestID, "invalid_status", "status must be delivered or read")
		return
	}

	_, err := h.messages.UpdateMessageStatus(ctx, request.MessageID, client.user.ID, request.Status)
	if err != nil {
		if errors.Is(err, domain.ErrReceiptNotFound) {
			h.writeWSError(client, envelope.RequestID, "receipt_not_found", "message receipt was not found for current user")
			return
		}
		h.logger.Error("update websocket message status", slog.Any("error", err))
		h.writeWSError(client, envelope.RequestID, "internal_error", "failed to update message status")
	}
}

func (h *Handler) handleWSSetPublicKey(ctx context.Context, client *wsClient, envelope wsInboundEnvelope) {
	var request struct {
		PublicKey string `json:"public_key"`
	}
	if !decodeWSData(client, envelope, &request) {
		return
	}
	request.PublicKey = strings.TrimSpace(request.PublicKey)
	if request.PublicKey == "" || len(request.PublicKey) > 16384 {
		h.writeWSError(client, envelope.RequestID, "invalid_public_key", "public_key is required and must contain at most 16384 characters")
		return
	}

	updatedUser, err := h.users.SetPublicKey(ctx, application.SetPublicKeyInput{
		UserID:           client.user.ID,
		PublicKey:        request.PublicKey,
		ExcludeSessionID: client.sessionID,
	})
	if err != nil {
		h.logger.Error("set websocket public key", slog.Any("error", err))
		h.writeWSError(client, envelope.RequestID, "internal_error", "failed to save public key")
		return
	}
	client.enqueue(newWSOutbound(wsEventPublicKey, envelope.RequestID, map[string]any{
		"user_id":    updatedUser.ID,
		"public_key": updatedUser.PublicKey,
	}))
}

func (h *Handler) handleWSGetPublicKey(ctx context.Context, client *wsClient, envelope wsInboundEnvelope) {
	var request struct {
		UserID string `json:"user_id"`
	}
	if !decodeWSData(client, envelope, &request) {
		return
	}
	if err := application.ValidateUUID(request.UserID, "user_id"); err != nil {
		h.writeWSError(client, envelope.RequestID, "invalid_user_id", err.Error())
		return
	}
	user, err := h.users.GetPublicKey(ctx, request.UserID)
	if err != nil {
		if errors.Is(err, domain.ErrUserNotFound) {
			h.writeWSError(client, envelope.RequestID, "user_not_found", "user was not found")
			return
		}
		h.logger.Error("get websocket public key", slog.Any("error", err))
		h.writeWSError(client, envelope.RequestID, "internal_error", "failed to load public key")
		return
	}
	client.enqueue(newWSOutbound(wsEventPublicKey, envelope.RequestID, map[string]any{
		"user_id":    user.ID,
		"public_key": user.PublicKey,
	}))
}

func decodeWSData(client *wsClient, envelope wsInboundEnvelope, dst any) bool {
	if len(envelope.Data) == 0 {
		envelope.Data = json.RawMessage(`{}`)
	}
	if err := json.Unmarshal(envelope.Data, dst); err != nil {
		client.enqueue(newWSOutbound(wsEventError, envelope.RequestID, wsErrorData{
			Code:    "invalid_data",
			Message: "event data must be valid JSON matching the event schema",
		}))
		return false
	}
	return true
}

func (h *Handler) writeWSError(client *wsClient, requestID, code, message string) {
	client.enqueue(newWSOutbound(wsEventError, requestID, wsErrorData{
		Code:    code,
		Message: message,
	}))
}

func (h *Handler) writeWSStoreOrValidationError(client *wsClient, requestID, operation string, err error) {
	var validationErr *domain.ValidationError
	switch {
	case errors.As(err, &validationErr):
		h.writeWSError(client, requestID, "invalid_request", validationErr.Error())
	case errors.Is(err, domain.ErrChatNotFound):
		h.writeWSError(client, requestID, "chat_not_found", "chat was not found")
	case errors.Is(err, domain.ErrNotChatMember):
		h.writeWSError(client, requestID, "not_chat_member", "current user is not a chat member")
	default:
		h.logger.Error(operation, slog.Any("error", err))
		h.writeWSError(client, requestID, "internal_error", "internal server error")
	}
}
