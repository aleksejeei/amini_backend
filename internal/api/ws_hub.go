package api

import (
	"sort"
	"sync"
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

func (h *Hub) BroadcastToUsers(userIDs []string, envelope wsOutboundEnvelope, exclude *wsClient) []string {
	targets := make([]*wsClient, 0)
	seenUsers := make(map[string]struct{}, len(userIDs))

	h.mu.RLock()
	for _, userID := range userIDs {
		if _, seen := seenUsers[userID]; seen {
			continue
		}
		seenUsers[userID] = struct{}{}
		for client := range h.connections[userID] {
			if exclude != nil && client == exclude {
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

func (h *Hub) BroadcastAll(envelope wsOutboundEnvelope, exclude *wsClient) {
	h.BroadcastToUsers(h.OnlineUserIDs(), envelope, exclude)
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
