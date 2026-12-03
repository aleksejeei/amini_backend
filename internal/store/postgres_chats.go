package store

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"amini/internal/domain"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const chatColumns = `id, type, title, created_by, created_at`

func scanChat(scanner rowScanner) (domain.Chat, error) {
	var chat domain.Chat
	err := scanner.Scan(&chat.ID, &chat.Type, &chat.Title, &chat.CreatedBy, &chat.CreatedAt)
	return chat, err
}

func (s *PostgresStore) CreateDirectChat(ctx context.Context, creatorID, otherUserID string) (domain.Chat, bool, error) {
	directKey := domain.DirectChatKey(creatorID, otherUserID)
	newChatID := uuid.NewString()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Chat{}, false, fmt.Errorf("begin create direct chat: %w", err)
	}
	defer tx.Rollback(ctx)

	var chatID string
	err = tx.QueryRow(ctx, `
		INSERT INTO chats (id, type, direct_key, created_by)
		VALUES ($1, 'direct', $2, $3)
		ON CONFLICT (direct_key) DO NOTHING
		RETURNING id
	`, newChatID, directKey, creatorID).Scan(&chatID)
	created := true
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return domain.Chat{}, false, fmt.Errorf("insert direct chat: %w", err)
		}
		created = false
		if err := tx.QueryRow(ctx, `SELECT id FROM chats WHERE direct_key = $1`, directKey).Scan(&chatID); err != nil {
			return domain.Chat{}, false, fmt.Errorf("load existing direct chat: %w", err)
		}
	}

	if created {
		if _, err := tx.Exec(ctx, `
			INSERT INTO chat_counters (chat_id, last_seq)
			VALUES ($1, 0)
			ON CONFLICT (chat_id) DO NOTHING
		`, chatID); err != nil {
			return domain.Chat{}, false, fmt.Errorf("insert direct chat counter: %w", err)
		}
		for _, userID := range []string{creatorID, otherUserID} {
			if _, err := tx.Exec(ctx, `
				INSERT INTO chat_members (chat_id, user_id, role)
				VALUES ($1, $2, 'member')
				ON CONFLICT (chat_id, user_id) DO NOTHING
			`, chatID, userID); err != nil {
				return domain.Chat{}, false, fmt.Errorf("insert direct chat member: %w", err)
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.Chat{}, false, fmt.Errorf("commit create direct chat: %w", err)
	}

	chat, err := s.GetChatForUser(ctx, chatID, creatorID)
	if err != nil {
		return domain.Chat{}, false, err
	}
	return chat, created, nil
}

func (s *PostgresStore) GetDirectChat(ctx context.Context, firstUserID, secondUserID string) (domain.Chat, error) {
	directKey := domain.DirectChatKey(firstUserID, secondUserID)
	var chatID string
	if err := s.pool.QueryRow(ctx, `
		SELECT id
		FROM chats
		WHERE type = 'direct' AND direct_key = $1
	`, directKey).Scan(&chatID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Chat{}, ErrChatNotFound
		}
		return domain.Chat{}, fmt.Errorf("get direct chat: %w", err)
	}
	return s.GetChatForUser(ctx, chatID, firstUserID)
}

func (s *PostgresStore) CreateGroupChat(ctx context.Context, creatorID, title string, memberIDs []string) (domain.Chat, error) {
	chatID := uuid.NewString()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Chat{}, fmt.Errorf("begin create group chat: %w", err)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `
		INSERT INTO chats (id, type, title, created_by)
		VALUES ($1, 'group', $2, $3)
	`, chatID, title, creatorID); err != nil {
		return domain.Chat{}, fmt.Errorf("insert group chat: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO chat_counters (chat_id, last_seq)
		VALUES ($1, 0)
	`, chatID); err != nil {
		return domain.Chat{}, fmt.Errorf("insert group chat counter: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO chat_members (chat_id, user_id, role)
		VALUES ($1, $2, 'owner')
	`, chatID, creatorID); err != nil {
		return domain.Chat{}, fmt.Errorf("insert group owner: %w", err)
	}

	seen := map[string]bool{creatorID: true}
	for _, memberID := range memberIDs {
		if seen[memberID] {
			continue
		}
		seen[memberID] = true
		if _, err := tx.Exec(ctx, `
			INSERT INTO chat_members (chat_id, user_id, role)
			VALUES ($1, $2, 'member')
		`, chatID, memberID); err != nil {
			return domain.Chat{}, fmt.Errorf("insert group member %s: %w", memberID, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.Chat{}, fmt.Errorf("commit create group chat: %w", err)
	}

	chat, err := s.GetChatForUser(ctx, chatID, creatorID)
	if err != nil {
		return domain.Chat{}, err
	}
	return chat, nil
}

func (s *PostgresStore) GetChatForUser(ctx context.Context, chatID, userID string) (domain.Chat, error) {
	chat, err := scanChat(s.pool.QueryRow(ctx, `
		SELECT `+chatColumns+`
		FROM chats
		WHERE id = $1
	`, chatID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Chat{}, ErrChatNotFound
		}
		return domain.Chat{}, fmt.Errorf("get chat: %w", err)
	}

	member, err := s.IsChatMember(ctx, chatID, userID)
	if err != nil {
		return domain.Chat{}, err
	}
	if !member {
		return domain.Chat{}, ErrNotChatMember
	}

	members, err := s.ListChatMembers(ctx, chatID)
	if err != nil {
		return domain.Chat{}, err
	}
	chat.Members = members
	return chat, nil
}

func (s *PostgresStore) ListChatsForUser(ctx context.Context, userID string) ([]domain.ChatSummary, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.type, c.title, c.created_by, c.created_at
		FROM chats c
		JOIN chat_members cm ON cm.chat_id = c.id
		WHERE cm.user_id = $1
		ORDER BY c.created_at DESC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list chats: %w", err)
	}

	chats := make([]domain.Chat, 0)
	for rows.Next() {
		chat, err := scanChat(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan chat: %w", err)
		}
		chats = append(chats, chat)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterate chats: %w", err)
	}
	rows.Close()

	summaries := make([]domain.ChatSummary, 0, len(chats))
	for _, chat := range chats {
		members, err := s.ListChatMembers(ctx, chat.ID)
		if err != nil {
			return nil, err
		}
		lastMessage, err := s.getLastMessage(ctx, chat.ID)
		if err != nil {
			return nil, err
		}
		unreadCount, err := s.countUnreadMessages(ctx, chat.ID, userID)
		if err != nil {
			return nil, err
		}
		summaries = append(summaries, domain.ChatSummary{
			ID:          chat.ID,
			Type:        chat.Type,
			Title:       chat.Title,
			CreatedBy:   chat.CreatedBy,
			CreatedAt:   chat.CreatedAt,
			Members:     members,
			LastMessage: lastMessage,
			UnreadCount: unreadCount,
		})
	}

	sort.SliceStable(summaries, func(i, j int) bool {
		leftTime := summaries[i].CreatedAt
		if summaries[i].LastMessage != nil {
			leftTime = summaries[i].LastMessage.CreatedAt
		}
		rightTime := summaries[j].CreatedAt
		if summaries[j].LastMessage != nil {
			rightTime = summaries[j].LastMessage.CreatedAt
		}
		return leftTime.After(rightTime)
	})
	return summaries, nil
}

func (s *PostgresStore) ListChatMembers(ctx context.Context, chatID string) ([]domain.ChatMember, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT cm.user_id, u.username, u.display_name, cm.role, cm.joined_at, cm.last_read_seq
		FROM chat_members cm
		JOIN users u ON u.id = cm.user_id
		WHERE cm.chat_id = $1
		ORDER BY cm.joined_at, lower(u.username)
	`, chatID)
	if err != nil {
		return nil, fmt.Errorf("list chat members: %w", err)
	}
	defer rows.Close()

	members := make([]domain.ChatMember, 0)
	for rows.Next() {
		var member domain.ChatMember
		if err := rows.Scan(
			&member.UserID,
			&member.Username,
			&member.DisplayName,
			&member.Role,
			&member.JoinedAt,
			&member.LastReadSeq,
		); err != nil {
			return nil, fmt.Errorf("scan chat member: %w", err)
		}
		members = append(members, member)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate chat members: %w", err)
	}
	return members, nil
}

func (s *PostgresStore) IsChatMember(ctx context.Context, chatID, userID string) (bool, error) {
	var exists bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM chat_members WHERE chat_id = $1 AND user_id = $2
		)
	`, chatID, userID).Scan(&exists); err != nil {
		return false, fmt.Errorf("check chat member: %w", err)
	}
	return exists, nil
}

func (s *PostgresStore) countUnreadMessages(ctx context.Context, chatID, userID string) (int, error) {
	var count int
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM message_recipients r
		JOIN messages m ON m.id = r.message_id
		JOIN chat_members cm ON cm.chat_id = m.chat_id AND cm.user_id = r.user_id
		WHERE m.chat_id = $1
		  AND r.user_id = $2
		  AND r.status <> 'read'
		  AND m.seq > cm.last_read_seq
		  AND m.deleted_at IS NULL
	`, chatID, userID).Scan(&count); err != nil {
		return 0, fmt.Errorf("count unread messages: %w", err)
	}
	return count, nil
}
