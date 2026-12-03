package websocket

import (
	"sort"
	"sync"

	"amini/internal/domain"
)

var (
	_ domain.RealtimePublisher = (*Hub)(nil)
	_ domain.PresenceProvider  = (*Hub)(nil)
)

type Hub struct {
	mu          sync.RWMutex
	connections map[string]map[*wsClient]struct{}
}

func NewHub() *Hub {
	return &Hub{
		connections: make(map[string]map[*wsClient]struct{}),
	}
}

func (h *Hub) Add(client *wsClient) (firstConnection bool, onlineUserIDs []string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	userID := client.user.ID
	if _, ok := h.connections[userID]; !ok {
		h.connections[userID] = make(map[*wsClient]struct{})
	}
	firstConnection = len(h.connections[userID]) == 0
	h.connections[userID][client] = struct{}{}

	onlineUserIDs = make([]string, 0, len(h.connections))
	for id := range h.connections {
		onlineUserIDs = append(onlineUserIDs, id)
	}
	sort.Strings(onlineUserIDs)
	return firstConnection, onlineUserIDs
}

func (h *Hub) Remove(client *wsClient) (lastConnection bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	userID := client.user.ID
	clients, ok := h.connections[userID]
	if !ok {
		return false
	}
	delete(clients, client)
	if len(clients) == 0 {
		delete(h.connections, userID)
		return true
	}
	return false
}

func (h *Hub) IsOnline(userID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.connections[userID]) > 0
}

func (h *Hub) IsUserOnline(userID string) bool {
	return h.IsOnline(userID)
}

func (h *Hub) OnlineUserIDs() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	ids := make([]string, 0, len(h.connections))
	for userID := range h.connections {
		ids = append(ids, userID)
	}
	sort.Strings(ids)
	return ids
}

func (h *Hub) PublishChatCreated(chat domain.Chat, memberIDs []string) {
	h.BroadcastToUsers(memberIDs, newWSOutbound(wsEventChat, "", map[string]any{
		"chat": chat,
	}), "")
}

func (h *Hub) PublishMessage(message domain.Message, memberIDs []string, excludeSessionID string) []string {
	return h.BroadcastToUsers(memberIDs, newWSOutbound(wsEventMessage, "", map[string]any{
		"message": message,
	}), excludeSessionID)
}

func (h *Hub) PublishReceiptUpdate(chatID string, receipt domain.MessageReceipt, memberIDs []string) {
	h.BroadcastToUsers(memberIDs, newWSOutbound(wsEventStatusUpdate, "", map[string]any{
		"chat_id": chatID,
		"receipt": receipt,
	}), "")
}

func (h *Hub) PublishPublicKeyUpdated(user domain.User, excludeSessionID string) {
	h.BroadcastAll(newWSOutbound(wsEventPublicKey, "", map[string]any{
		"user_id":    user.ID,
		"public_key": user.PublicKey,
	}), excludeSessionID)
}

func (h *Hub) BroadcastToUsers(userIDs []string, envelope wsOutboundEnvelope, excludeSessionID string) []string {
	targets := make([]*wsClient, 0)
	seenUsers := make(map[string]struct{}, len(userIDs))

	h.mu.RLock()
	for _, userID := range userIDs {
		if _, seen := seenUsers[userID]; seen {
			continue
		}
		seenUsers[userID] = struct{}{}
		for client := range h.connections[userID] {
			if excludeSessionID != "" && client.sessionID == excludeSessionID {
				continue
			}
			targets = append(targets, client)
		}
	}
	h.mu.RUnlock()

	deliveredUsers := make(map[string]struct{})
	for _, target := range targets {
		if target.enqueue(envelope) {
			deliveredUsers[target.user.ID] = struct{}{}
		}
	}

	result := make([]string, 0, len(deliveredUsers))
	for userID := range deliveredUsers {
		result = append(result, userID)
	}
	sort.Strings(result)
	return result
}

func (h *Hub) BroadcastAll(envelope wsOutboundEnvelope, excludeSessionID string) {
	h.BroadcastToUsers(h.OnlineUserIDs(), envelope, excludeSessionID)
}

func (h *Hub) CloseAll() {
	clients := make([]*wsClient, 0)
	h.mu.RLock()
	for _, userClients := range h.connections {
		for client := range userClients {
			clients = append(clients, client)
		}
	}
	h.mu.RUnlock()
	for _, client := range clients {
		client.close()
	}
}
