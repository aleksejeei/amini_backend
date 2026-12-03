package api

import (
	"context"
	"log"
	"time"

	"amini/internal/domain"
)

func (s *Server) publishNewChat(chat domain.Chat) {
	memberIDs := make([]string, 0, len(chat.Members))
	for _, member := range chat.Members {
		memberIDs = append(memberIDs, member.UserID)
	}
	s.hub.BroadcastToUsers(memberIDs, newWSOutbound(wsEventChat, "", map[string]any{
		"chat": chat,
	}), nil)
}

func (s *Server) publishNewMessage(ctx context.Context, origin *wsClient, message domain.Message) {
	members, err := s.store.ListChatMembers(ctx, message.ChatID)
	if err != nil {
		log.Printf("list chat members for message broadcast: %v", err)
		return
	}
	memberIDs := make([]string, 0, len(members))
	for _, member := range members {
		memberIDs = append(memberIDs, member.UserID)
	}

	deliveredUserIDs := s.hub.BroadcastToUsers(memberIDs, newWSOutbound(wsEventMessage, "", map[string]any{
		"message": message,
	}), origin)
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
		updatedReceipt, err := s.store.UpsertReceipt(ctx, message.ID, receipt.UserID, domain.MessageStatusDelivered)
		if err != nil {
			log.Printf("mark message %s delivered for user %s: %v", message.ID, receipt.UserID, err)
			continue
		}
		if updatedReceipt.Status == domain.MessageStatusDelivered {
			s.publishReceiptUpdate(ctx, message.ChatID, updatedReceipt)
		}
	}
}

func (s *Server) markPendingMessagesDelivered(userID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	messages, err := s.store.ListMessagesPendingDelivery(ctx, userID, 500)
	if err != nil {
		log.Printf("list pending deliveries for user %s: %v", userID, err)
		return
	}
	for _, message := range messages {
		if !s.hub.IsOnline(userID) {
			return
		}
		receipt, err := s.store.UpsertReceipt(ctx, message.ID, userID, domain.MessageStatusDelivered)
		if err != nil {
			log.Printf("mark pending message %s delivered for user %s: %v", message.ID, userID, err)
			continue
		}
		if receipt.Status == domain.MessageStatusDelivered {
			s.publishReceiptUpdate(ctx, message.ChatID, receipt)
		}
	}
}

func (s *Server) publishReceiptUpdate(ctx context.Context, chatID string, receipt domain.MessageReceipt) {
	members, err := s.store.ListChatMembers(ctx, chatID)
	if err != nil {
		log.Printf("list chat members for receipt broadcast: %v", err)
		return
	}
	memberIDs := make([]string, 0, len(members))
	for _, member := range members {
		memberIDs = append(memberIDs, member.UserID)
	}
	s.hub.BroadcastToUsers(memberIDs, newWSOutbound(wsEventStatusUpdate, "", map[string]any{
		"chat_id": chatID,
		"receipt": receipt,
	}), nil)
}
