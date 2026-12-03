package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"amini/internal/domain"
	"amini/internal/store"

	"github.com/gorilla/websocket"
)

func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		token = bearerToken(r)
	}
	if token == "" {
		writeError(w, http.StatusUnauthorized, "missing_token", "token query parameter or Authorization Bearer token is required")
		return
	}
	userID, err := s.tokens.Parse(token)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid_token", "token is invalid or expired")
		return
	}
	user, err := s.store.GetUserByID(r.Context(), userID)
	if err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			writeError(w, http.StatusUnauthorized, "invalid_token", "token user no longer exists")
			return
		}
		s.writeInternalError(w, "load websocket user", err)
		return
	}

	upgrader := websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		CheckOrigin: func(r *http.Request) bool {
			origin := r.Header.Get("Origin")
			return origin == "" || s.isOriginAllowed(origin)
		},
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	client := newWSClient(conn, user)
	firstConnection, onlineUserIDs := s.hub.Add(client)
	go client.writePump()

	client.enqueue(newWSOutbound(wsEventOnlineList, "", map[string]any{
		"user_ids": onlineUserIDs,
	}))
	if firstConnection {
		s.hub.BroadcastAll(newWSOutbound(wsEventPresence, "", map[string]any{
			"user_id": user.ID,
			"online":  true,
			"at":      time.Now().UTC(),
		}), client)
	}

	go s.readPump(client)
	go s.markPendingMessagesDelivered(user.ID)
}

func (s *Server) readPump(client *wsClient) {
	defer func() {
		lastConnection := s.hub.Remove(client)
		client.close()
		if lastConnection {
			s.hub.BroadcastAll(newWSOutbound(wsEventPresence, "", map[string]any{
				"user_id": client.user.ID,
				"online":  false,
				"at":      time.Now().UTC(),
			}), nil)
		}
	}()

	client.conn.SetReadLimit(s.cfg.WSMaxMessageBytes)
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
			s.writeWSError(client, envelope.RequestID, "invalid_event", "event type is required")
			continue
		}
		s.handleWSInbound(client, envelope)
	}
}

func (s *Server) handleWSInbound(client *wsClient, envelope wsInboundEnvelope) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	switch envelope.Type {
	case wsEventPing:
		client.enqueue(newWSOutbound(wsEventPong, envelope.RequestID, nil))
	case wsEventMessage:
		s.handleWSMessage(ctx, client, envelope)
	case wsEventSyncChat:
		s.handleWSSyncChat(ctx, client, envelope)
	case wsEventMessageStatus:
		s.handleWSMessageStatus(ctx, client, envelope)
	case wsEventSetPublicKey:
		s.handleWSSetPublicKey(ctx, client, envelope)
	case wsEventGetPublicKey:
		s.handleWSGetPublicKey(ctx, client, envelope)
	default:
		s.writeWSError(client, envelope.RequestID, "unknown_event", "unknown websocket event type")
	}
}

func (s *Server) handleWSMessage(ctx context.Context, client *wsClient, envelope wsInboundEnvelope) {
	var request sendMessageRequest
	if !decodeWSData(client, envelope, &request) {
		return
	}
	request.ChatID = strings.TrimSpace(request.ChatID)

	message, created, err := s.createChatMessage(ctx, client.user.ID, request)
	if err != nil {
		s.writeWSStoreOrValidationError(client, envelope.RequestID, "create websocket message", err)
		return
	}

	client.enqueue(newWSOutbound(wsEventMessageSaved, envelope.RequestID, map[string]any{
		"message": message,
		"created": created,
	}))
	if created {
		s.publishNewMessage(ctx, client, message)
	}
}

func (s *Server) handleWSSyncChat(ctx context.Context, client *wsClient, envelope wsInboundEnvelope) {
	var request struct {
		ChatID   string `json:"chat_id"`
		AfterSeq int64  `json:"after_seq"`
		Limit    int    `json:"limit"`
	}
	if !decodeWSData(client, envelope, &request) {
		return
	}
	request.ChatID = strings.TrimSpace(request.ChatID)
	if err := validateUUID(request.ChatID, "chat_id"); err != nil {
		s.writeWSError(client, envelope.RequestID, "invalid_chat_id", err.Error())
		return
	}
	if request.AfterSeq < 0 {
		s.writeWSError(client, envelope.RequestID, "invalid_sequence", "after_seq must be non-negative")
		return
	}
	if request.Limit == 0 {
		request.Limit = 100
	}
	if request.Limit < 0 || request.Limit > 500 {
		s.writeWSError(client, envelope.RequestID, "invalid_limit", "limit must be between 1 and 500")
		return
	}

	response, err := s.buildChatSync(ctx, request.ChatID, client.user.ID, request.AfterSeq, request.Limit)
	if err != nil {
		s.writeWSStoreOrValidationError(client, envelope.RequestID, "sync websocket chat", err)
		return
	}
	client.enqueue(newWSOutbound(wsEventSyncResult, envelope.RequestID, response))
}

func (s *Server) handleWSMessageStatus(ctx context.Context, client *wsClient, envelope wsInboundEnvelope) {
	var request struct {
		MessageID string `json:"message_id"`
		Status    string `json:"status"`
	}
	if !decodeWSData(client, envelope, &request) {
		return
	}
	if err := validateUUID(request.MessageID, "message_id"); err != nil {
		s.writeWSError(client, envelope.RequestID, "invalid_message_id", err.Error())
		return
	}
	if request.Status != domain.MessageStatusDelivered && request.Status != domain.MessageStatusRead {
		s.writeWSError(client, envelope.RequestID, "invalid_status", "status must be delivered or read")
		return
	}

	receipt, err := s.store.UpsertReceipt(ctx, request.MessageID, client.user.ID, request.Status)
	if err != nil {
		if errors.Is(err, store.ErrReceiptNotFound) {
			s.writeWSError(client, envelope.RequestID, "receipt_not_found", "message receipt was not found for current user")
			return
		}
		s.writeWSError(client, envelope.RequestID, "internal_error", "failed to update message status")
		log.Printf("update websocket message status: %v", err)
		return
	}
	message, err := s.store.GetMessage(ctx, request.MessageID)
	if err != nil {
		s.writeWSError(client, envelope.RequestID, "internal_error", "failed to load message")
		log.Printf("load websocket message for status: %v", err)
		return
	}
	s.publishReceiptUpdate(ctx, message.ChatID, receipt)
}

func (s *Server) handleWSSetPublicKey(ctx context.Context, client *wsClient, envelope wsInboundEnvelope) {
	var request struct {
		PublicKey string `json:"public_key"`
	}
	if !decodeWSData(client, envelope, &request) {
		return
	}
	request.PublicKey = strings.TrimSpace(request.PublicKey)
	if request.PublicKey == "" || len(request.PublicKey) > 16384 {
		s.writeWSError(client, envelope.RequestID, "invalid_public_key", "public_key is required and must contain at most 16384 characters")
		return
	}

	updatedUser, err := s.store.SetUserPublicKey(ctx, client.user.ID, request.PublicKey)
	if err != nil {
		s.writeWSError(client, envelope.RequestID, "internal_error", "failed to save public key")
		log.Printf("set websocket public key: %v", err)
		return
	}
	data := map[string]any{
		"user_id":    updatedUser.ID,
		"public_key": updatedUser.PublicKey,
	}
	client.enqueue(newWSOutbound(wsEventPublicKey, envelope.RequestID, data))
	s.hub.BroadcastAll(newWSOutbound(wsEventPublicKey, "", data), client)
}

func (s *Server) handleWSGetPublicKey(ctx context.Context, client *wsClient, envelope wsInboundEnvelope) {
	var request struct {
		UserID string `json:"user_id"`
	}
	if !decodeWSData(client, envelope, &request) {
		return
	}
	if err := validateUUID(request.UserID, "user_id"); err != nil {
		s.writeWSError(client, envelope.RequestID, "invalid_user_id", err.Error())
		return
	}
	user, err := s.store.GetUserByID(ctx, request.UserID)
	if err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			s.writeWSError(client, envelope.RequestID, "user_not_found", "user was not found")
			return
		}
		s.writeWSError(client, envelope.RequestID, "internal_error", "failed to load public key")
		log.Printf("get websocket public key: %v", err)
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

func (s *Server) writeWSError(client *wsClient, requestID, code, message string) {
	client.enqueue(newWSOutbound(wsEventError, requestID, wsErrorData{
		Code:    code,
		Message: message,
	}))
}

func (s *Server) writeWSStoreOrValidationError(client *wsClient, requestID, operation string, err error) {
	var validationErr *validationError
	switch {
	case errors.As(err, &validationErr):
		s.writeWSError(client, requestID, "invalid_request", validationErr.Error())
	case errors.Is(err, store.ErrChatNotFound):
		s.writeWSError(client, requestID, "chat_not_found", "chat was not found")
	case errors.Is(err, store.ErrNotChatMember):
		s.writeWSError(client, requestID, "not_chat_member", "current user is not a chat member")
	default:
		log.Printf("%s: %v", operation, err)
		s.writeWSError(client, requestID, "internal_error", "internal server error")
	}
}
