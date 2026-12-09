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

	gorillaws "github.com/gorilla/websocket"
)

const (
	closeBadRequest   = 4400
	closeUnauthorized = 4401
	closeForbidden    = 4403
	closeRateLimited  = 4429
)

type Handler struct {
	auth     *application.AuthService
	messages *application.MessageService
	chats    *application.ChatService
	syncRepo domain.SyncRepository
	hub      *Hub
	upgrader gorillaws.Upgrader
	timeout  time.Duration
	logger   *slog.Logger
}

func NewHandler(auth *application.AuthService, messages *application.MessageService, chats *application.ChatService, syncRepo domain.SyncRepository, hub *Hub, origins origin.Policy, authTimeout time.Duration, logger *slog.Logger) *Handler {
	return &Handler{
		auth: auth, messages: messages, chats: chats, syncRepo: syncRepo, hub: hub, timeout: authTimeout, logger: logger,
		upgrader: gorillaws.Upgrader{
			ReadBufferSize: 4096, WriteBufferSize: 8192,
			CheckOrigin: func(r *http.Request) bool {
				originHeader := r.Header.Get("Origin")
				return originHeader == "" || origins.Allows(originHeader)
			},
		},
	}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("token") != "" {
		http.Error(w, "tokens are not allowed in websocket URL", http.StatusBadRequest)
		return
	}
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	conn.SetReadLimit(64 * 1024)
	_ = conn.SetReadDeadline(time.Now().Add(h.timeout))
	var authEvent inboundEvent
	if err := conn.ReadJSON(&authEvent); err != nil || (authEvent.Type != "auth" && authEvent.Type != "reauth") || strings.TrimSpace(authEvent.Token) == "" {
		writeClose(conn, closeBadRequest, "first websocket event must be auth")
		return
	}
	authContext, err := h.auth.AuthenticateAccessToken(r.Context(), authEvent.Token)
	if err != nil {
		writeClose(conn, closeUnauthorized, "access token is invalid")
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	c := &client{hub: h.hub, conn: conn, send: make(chan outgoingEvent, 64), userID: authContext.User.ID, deviceID: authContext.Device.ID, tokenExpiresAt: authContext.AccessTokenExpiresAt}
	h.hub.register(c)
	defer h.hub.unregister(c)
	defer conn.Close()
	go h.writePump(c)
	go h.monitorTokenExpiry(c)

	lastSyncSeq := int64(0)
	if h.syncRepo != nil {
		if seq, err := h.syncRepo.GetLastSyncSeq(r.Context(), authContext.Device.ID); err == nil {
			lastSyncSeq = seq
		}
	}
	c.enqueue(outgoingEvent{Type: "auth_ok", Payload: map[string]any{
		"user_id": authContext.User.ID, "device_id": authContext.Device.ID, "session_id": authContext.Session.ID,
		"last_sync_seq": lastSyncSeq, "online": h.hub.OnlineUsers(),
	}})

	messageAttempts := make([]time.Time, 0, 30)
	for {
		var event inboundEvent
		if err := conn.ReadJSON(&event); err != nil {
			return
		}
		switch event.Type {
		case "reauth":
			h.handleReauth(c, event)
		case "message":
			now := time.Now()
			cutoff := now.Add(-time.Minute)
			kept := messageAttempts[:0]
			for _, attempt := range messageAttempts {
				if attempt.After(cutoff) {
					kept = append(kept, attempt)
				}
			}
			messageAttempts = kept
			if len(messageAttempts) >= 30 {
				writeControlClose(c.conn, closeRateLimited, "message rate limit exceeded")
				_ = c.conn.Close()
				return
			}
			messageAttempts = append(messageAttempts, now)
			h.handleMessage(c, event)
		case "ack":
			h.handleAck(c, event)
		case "read":
			h.handleRead(c, event)
		case "online_list":
			c.enqueue(outgoingEvent{Type: "online_list", Payload: map[string]any{"users": h.hub.OnlineUsers()}})
		case "ping":
			c.enqueue(outgoingEvent{Type: "pong", Payload: map[string]any{"time": time.Now().UTC()}})
		default:
			c.enqueue(errorEvent("BAD_EVENT", "unsupported websocket event type"))
		}
	}
}

func (h *Handler) handleReauth(c *client, event inboundEvent) {
	if strings.TrimSpace(event.Token) == "" {
		c.enqueue(errorEvent("BAD_EVENT", "token is required"))
		return
	}
	authContext, err := h.auth.AuthenticateAccessToken(context.Background(), event.Token)
	if err != nil || authContext.User.ID != c.userID || authContext.Device.ID != c.deviceID {
		writeControlClose(c.conn, closeUnauthorized, "access token is invalid")
		_ = c.conn.Close()
		return
	}
	c.mu.Lock()
	c.tokenExpiresAt = authContext.AccessTokenExpiresAt
	c.mu.Unlock()
	c.enqueue(outgoingEvent{Type: "auth_ok", Payload: map[string]any{"user_id": c.userID, "device_id": c.deviceID, "session_id": authContext.Session.ID}})
}

func (h *Handler) handleMessage(c *client, event inboundEvent) {
	var payload messagePayload
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		c.enqueue(errorEvent("BAD_EVENT", "message payload is invalid"))
		return
	}
	keys := make([]domain.MessageKeyInput, 0, len(payload.Keys))
	for _, key := range payload.Keys {
		keys = append(keys, domain.MessageKeyInput{DeviceID: key.DeviceID, WrappedKey: key.WrappedKey, Algorithm: key.Algorithm})
	}
	result, err := h.messages.SendMessage(context.Background(), application.SendMessageInput{
		UserID: c.userID, DeviceID: c.deviceID, ChatID: payload.ChatID, ToUserID: payload.To, ClientMsgID: payload.ClientMsgID,
		Type: payload.Type, Ciphertext: payload.Ciphertext, IV: payload.IV, Keys: keys, Mentions: payload.Mentions, ChatResolver: h.chats,
	})
	if err != nil {
		c.enqueue(sanitizedErrorEvent("MESSAGE_REJECTED", err))
		return
	}
	c.enqueue(outgoingEvent{Type: "message_saved", Payload: map[string]any{
		"message_id": result.Stored.Message.ID, "chat_id": result.Stored.Message.ChatID, "client_msg_id": result.Stored.Message.ClientMsgID,
		"chat_seq": result.Stored.Message.ChatSeq, "status": "sent", "duplicate": result.Duplicate, "received_at": result.Stored.Message.CreatedAt,
	}})
}

func (h *Handler) handleAck(c *client, event inboundEvent) {
	var payload ackPayload
	if err := json.Unmarshal(event.Payload, &payload); err != nil || payload.MessageID == "" {
		c.enqueue(errorEvent("BAD_EVENT", "ack payload is invalid"))
		return
	}
	if err := h.messages.AckDelivered(context.Background(), c.userID, c.deviceID, payload.MessageID); err != nil {
		c.enqueue(sanitizedErrorEvent("ACK_REJECTED", err))
	}
}

func (h *Handler) handleRead(c *client, event inboundEvent) {
	var payload readPayload
	if err := json.Unmarshal(event.Payload, &payload); err != nil || payload.ChatID == "" {
		c.enqueue(errorEvent("BAD_EVENT", "read payload is invalid"))
		return
	}
	if err := h.messages.MarkRead(context.Background(), c.userID, c.deviceID, payload.ChatID, payload.UpToSeq); err != nil {
		c.enqueue(sanitizedErrorEvent("READ_REJECTED", err))
	}
}

func (h *Handler) writePump(c *client) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case event := <-c.send:
			if err := c.conn.WriteJSON(event); err != nil {
				c.mu.Lock()
				c.closed = true
				c.mu.Unlock()
				return
			}
		case <-ticker.C:
			if err := c.conn.WriteControl(gorillaws.PingMessage, nil, time.Now().Add(5*time.Second)); err != nil {
				return
			}
		}
	}
}

func (h *Handler) monitorTokenExpiry(c *client) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for range ticker.C {
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return
		}
		expiresAt := c.tokenExpiresAt
		alreadyNotified := c.lastExpiryNotify.Equal(expiresAt)
		remaining := time.Until(expiresAt)
		if remaining <= 0 {
			c.mu.Unlock()
			writeControlClose(c.conn, closeUnauthorized, "access token expired")
			_ = c.conn.Close()
			return
		}
		if remaining <= time.Minute && !alreadyNotified {
			c.lastExpiryNotify = expiresAt
			c.mu.Unlock()
			c.enqueue(outgoingEvent{Type: "token_expiring", Payload: map[string]any{"expires_at": expiresAt, "expires_in": int(remaining.Seconds())}})
			continue
		}
		c.mu.Unlock()
	}
}

func sanitizedErrorEvent(code string, err error) outgoingEvent {
	var validationErr *domain.ValidationError
	switch {
	case errors.As(err, &validationErr):
		return errorEvent(code, "request validation failed")
	case errors.Is(err, domain.ErrAccessDenied):
		return errorEvent(code, "access denied")
	case errors.Is(err, domain.ErrChatNotFound), errors.Is(err, domain.ErrMessageNotFound):
		return errorEvent(code, "object not found")
	case errors.Is(err, domain.ErrConflict):
		return errorEvent(code, "conflicting request")
	default:
		return errorEvent(code, "request rejected")
	}
}

func errorEvent(code, message string) outgoingEvent {
	return outgoingEvent{Type: "error", Payload: errorPayload{Code: code, Message: message}}
}

func writeClose(conn *gorillaws.Conn, code int, message string) {
	writeControlClose(conn, code, message)
	_ = conn.Close()
}

func writeControlClose(conn websocketConn, code int, message string) {
	payload := gorillaws.FormatCloseMessage(code, message)
	_ = conn.WriteControl(gorillaws.CloseMessage, payload, time.Now().Add(time.Second))
}
