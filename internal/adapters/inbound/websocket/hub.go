package websocket

import (
	"sync"
	"time"

	"amini/internal/domain"

	"github.com/google/uuid"
	gorillaws "github.com/gorilla/websocket"
)

type client struct {
	hub      *Hub
	conn     websocketConn
	send     chan outgoingEvent
	userID   string
	deviceID string

	mu               sync.Mutex
	tokenExpiresAt   time.Time
	lastExpiryNotify time.Time
	closed           bool
}

type websocketConn interface {
	WriteJSON(value any) error
	WriteControl(messageType int, data []byte, deadline time.Time) error
	Close() error
}

type connectionMetrics interface {
	WebSocketConnected()
	WebSocketDisconnected()
}

type Hub struct {
	mu            sync.RWMutex
	clients       map[*client]struct{}
	byDevice      map[string]map[*client]struct{}
	userCounts    map[string]int
	offlineTimers map[string]*time.Timer
	messageRate   map[string][]time.Time
	offlineDelay  time.Duration
	metrics       connectionMetrics
}

func NewHub(metrics ...connectionMetrics) *Hub {
	h := &Hub{
		clients: make(map[*client]struct{}), byDevice: make(map[string]map[*client]struct{}),
		userCounts: make(map[string]int), offlineTimers: make(map[string]*time.Timer), messageRate: make(map[string][]time.Time), offlineDelay: 10 * time.Second,
	}
	if len(metrics) > 0 {
		h.metrics = metrics[0]
	}
	return h
}

func (h *Hub) register(c *client) {
	if h.metrics != nil {
		h.metrics.WebSocketConnected()
	}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	if h.byDevice[c.deviceID] == nil {
		h.byDevice[c.deviceID] = make(map[*client]struct{})
	}
	h.byDevice[c.deviceID][c] = struct{}{}
	wasOffline := h.userCounts[c.userID] == 0
	h.userCounts[c.userID]++
	if timer := h.offlineTimers[c.userID]; timer != nil {
		timer.Stop()
		delete(h.offlineTimers, c.userID)
	}
	h.mu.Unlock()
	if wasOffline {
		h.broadcast(domain.RealtimeEvent{Type: "presence", Payload: map[string]any{"user_id": c.userID, "online": true}})
	}
}

func (h *Hub) unregister(c *client) {
	h.mu.Lock()
	if _, ok := h.clients[c]; !ok {
		h.mu.Unlock()
		return
	}
	if h.metrics != nil {
		h.metrics.WebSocketDisconnected()
	}
	delete(h.clients, c)
	if clients := h.byDevice[c.deviceID]; clients != nil {
		delete(clients, c)
		if len(clients) == 0 {
			delete(h.byDevice, c.deviceID)
		}
	}
	h.userCounts[c.userID]--
	offline := h.userCounts[c.userID] <= 0
	if offline {
		delete(h.userCounts, c.userID)
		userID := c.userID
		h.offlineTimers[userID] = time.AfterFunc(h.offlineDelay, func() {
			h.mu.Lock()
			if h.userCounts[userID] > 0 {
				delete(h.offlineTimers, userID)
				h.mu.Unlock()
				return
			}
			delete(h.offlineTimers, userID)
			h.mu.Unlock()
			h.broadcast(domain.RealtimeEvent{Type: "presence", Payload: map[string]any{"user_id": userID, "online": false}})
		})
	}
	h.mu.Unlock()
}

func (h *Hub) PublishToDevice(deviceID string, event domain.RealtimeEvent) {
	h.mu.RLock()
	clients := make([]*client, 0, len(h.byDevice[deviceID]))
	for c := range h.byDevice[deviceID] {
		clients = append(clients, c)
	}
	h.mu.RUnlock()
	if event.ID == "" {
		event.ID = uuid.NewString()
	}
	out := outgoingEvent{Type: event.Type, ID: event.ID, Payload: event.Payload}
	for _, c := range clients {
		c.enqueue(out)
	}
}

func (h *Hub) DisconnectDevice(deviceID string, reason string) {
	h.mu.RLock()
	clients := make([]*client, 0, len(h.byDevice[deviceID]))
	for c := range h.byDevice[deviceID] {
		clients = append(clients, c)
	}
	h.mu.RUnlock()
	for _, c := range clients {
		_ = c.conn.WriteControl(gorillaws.CloseMessage, gorillaws.FormatCloseMessage(closeForbidden, reason), time.Now().Add(time.Second))
		_ = c.conn.Close()
	}
}

func (h *Hub) DisconnectUser(userID string, reason string) {
	h.mu.RLock()
	clients := make([]*client, 0)
	for c := range h.clients {
		if c.userID == userID {
			clients = append(clients, c)
		}
	}
	h.mu.RUnlock()
	payload := gorillaws.FormatCloseMessage(closeForbidden, reason)
	for _, c := range clients {
		_ = c.conn.WriteControl(gorillaws.CloseMessage, payload, time.Now().Add(time.Second))
		_ = c.conn.Close()
	}
}

func (h *Hub) broadcast(event domain.RealtimeEvent) {
	h.mu.RLock()
	clients := make([]*client, 0, len(h.clients))
	for c := range h.clients {
		clients = append(clients, c)
	}
	h.mu.RUnlock()
	if event.ID == "" {
		event.ID = uuid.NewString()
	}
	out := outgoingEvent{Type: event.Type, ID: event.ID, Payload: event.Payload}
	for _, c := range clients {
		c.enqueue(out)
	}
}

func (h *Hub) AllowMessage(userID string, limit int, window time.Duration, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	cutoff := now.Add(-window)
	events := h.messageRate[userID]
	kept := events[:0]
	for _, eventAt := range events {
		if eventAt.After(cutoff) {
			kept = append(kept, eventAt)
		}
	}
	if len(kept) >= limit {
		h.messageRate[userID] = kept
		return false
	}
	h.messageRate[userID] = append(kept, now)
	return true
}

func (h *Hub) OnlineUsers() []string {
	h.mu.RLock()
	users := make([]string, 0, len(h.userCounts))
	for userID := range h.userCounts {
		users = append(users, userID)
	}
	h.mu.RUnlock()
	return users
}

func (c *client) enqueue(event outgoingEvent) {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return
	}
	select {
	case c.send <- event:
	default:
	}
}
