package postgresstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"amini/internal/domain"

	"github.com/jackc/pgx/v5"
)

func scanChat(scanner rowScanner) (domain.Chat, error) {
	var chat domain.Chat
	var chatType string
	err := scanner.Scan(&chat.ID, &chatType, &chat.Title, &chat.CreatedBy, &chat.CreatedAt)
	chat.Type = domain.ChatType(chatType)
	return chat, err
}

func scanChatMember(scanner rowScanner) (domain.ChatMember, error) {
	var member domain.ChatMember
	var role string
	err := scanner.Scan(&member.ChatID, &member.UserID, &role, &member.JoinedAt, &member.LeftAt, &member.VisibleFromSeq, &member.LastReadSeq)
	member.Role = domain.ChatMemberRole(role)
	return member, err
}

func (s *Store) CreateDirectChat(ctx context.Context, input domain.CreateDirectChatInput) (domain.ChatWithMembers, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.ChatWithMembers{}, fmt.Errorf("begin create direct chat transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	chat, err := scanChat(tx.QueryRow(ctx, `
		INSERT INTO chats (id, type, title, direct_key, created_by, created_at)
		VALUES ($1, 'direct', NULL, $2, $3, $4)
		RETURNING id, type, title, created_by, created_at
	`, input.ID, input.DirectKey, input.CreatedBy, input.CreatedAt))
	if err != nil {
		if isUniqueViolation(err) {
			_ = tx.Rollback(ctx)
			return s.GetDirectChatByKey(ctx, input.DirectKey)
		}
		return domain.ChatWithMembers{}, fmt.Errorf("create direct chat: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO chat_counters (chat_id) VALUES ($1)`, chat.ID); err != nil {
		return domain.ChatWithMembers{}, fmt.Errorf("create chat counter: %w", err)
	}

	members := make([]domain.ChatMember, 0, 2)
	for _, userID := range []string{input.FirstUser, input.SecondUser} {
		member, err := scanChatMember(tx.QueryRow(ctx, `
			INSERT INTO chat_members (chat_id, user_id, role, joined_at, visible_from_seq)
			VALUES ($1, $2, 'member', $3, 0)
			RETURNING chat_id, user_id, role, joined_at, left_at, visible_from_seq, last_read_seq
		`, chat.ID, userID, input.CreatedAt))
		if err != nil {
			return domain.ChatWithMembers{}, fmt.Errorf("create direct chat member: %w", err)
		}
		members = append(members, member)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ChatWithMembers{}, fmt.Errorf("commit create direct chat: %w", err)
	}
	return domain.ChatWithMembers{Chat: chat, Members: members}, nil
}

func (s *Store) GetDirectChatByKey(ctx context.Context, directKey string) (domain.ChatWithMembers, error) {
	chat, err := scanChat(s.pool.QueryRow(ctx, `
		SELECT id, type, title, created_by, created_at
		FROM chats
		WHERE type = 'direct' AND direct_key = $1
	`, directKey))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ChatWithMembers{}, domain.ErrChatNotFound
		}
		return domain.ChatWithMembers{}, fmt.Errorf("get direct chat: %w", err)
	}
	members, err := s.ListActiveMembers(ctx, chat.ID)
	if err != nil {
		return domain.ChatWithMembers{}, err
	}
	return domain.ChatWithMembers{Chat: chat, Members: members}, nil
}

func (s *Store) ListChatsByUser(ctx context.Context, userID string) ([]domain.Chat, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.type, c.title, c.created_by, c.created_at
		FROM chats c
		JOIN chat_members cm ON cm.chat_id = c.id
		WHERE cm.user_id = $1 AND cm.left_at IS NULL
		ORDER BY c.created_at DESC, c.id
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list chats: %w", err)
	}
	defer rows.Close()

	chats := make([]domain.Chat, 0)
	for rows.Next() {
		chat, err := scanChat(rows)
		if err != nil {
			return nil, fmt.Errorf("scan chat: %w", err)
		}
		chats = append(chats, chat)
	}
	return chats, rows.Err()
}

func (s *Store) GetChatForUser(ctx context.Context, chatID, userID string) (domain.ChatWithMembers, error) {
	chat, err := scanChat(s.pool.QueryRow(ctx, `
		SELECT id, type, title, created_by, created_at
		FROM chats
		WHERE id = $1
	`, chatID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ChatWithMembers{}, domain.ErrChatNotFound
		}
		return domain.ChatWithMembers{}, fmt.Errorf("get chat: %w", err)
	}

	var activeCount int
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM chat_members
		WHERE chat_id = $1 AND user_id = $2 AND left_at IS NULL
	`, chatID, userID).Scan(&activeCount); err != nil {
		return domain.ChatWithMembers{}, fmt.Errorf("check chat membership: %w", err)
	}
	if activeCount == 0 {
		return domain.ChatWithMembers{}, domain.ErrNotChatMember
	}
	members, err := s.ListActiveMembers(ctx, chatID)
	if err != nil {
		return domain.ChatWithMembers{}, err
	}
	return domain.ChatWithMembers{Chat: chat, Members: members}, nil
}

func (s *Store) ListActiveMembers(ctx context.Context, chatID string) ([]domain.ChatMember, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT chat_id, user_id, role, joined_at, left_at, visible_from_seq, last_read_seq
		FROM chat_members
		WHERE chat_id = $1 AND left_at IS NULL
		ORDER BY joined_at, user_id
	`, chatID)
	if err != nil {
		return nil, fmt.Errorf("list active chat members: %w", err)
	}
	defer rows.Close()

	members := make([]domain.ChatMember, 0)
	for rows.Next() {
		member, err := scanChatMember(rows)
		if err != nil {
			return nil, fmt.Errorf("scan chat member: %w", err)
		}
		members = append(members, member)
	}
	return members, rows.Err()
}

func (s *Store) CreateGroupChat(ctx context.Context, input domain.CreateGroupChatInput) (domain.ChatWithMembers, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.ChatWithMembers{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	chat, err := scanChat(tx.QueryRow(ctx, `
		INSERT INTO chats (id,type,title,direct_key,created_by,created_at) VALUES ($1,'group',$2,NULL,$3,$4)
		RETURNING id,type,title,created_by,created_at`, input.ID, input.Title, input.CreatedBy, input.CreatedAt))
	if err != nil {
		return domain.ChatWithMembers{}, fmt.Errorf("create group chat: %w", err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO chat_counters(chat_id) VALUES($1)`, chat.ID); err != nil {
		return domain.ChatWithMembers{}, err
	}
	members := make([]domain.ChatMember, 0, len(input.MemberIDs)+1)
	for _, userID := range append([]string{input.CreatedBy}, input.MemberIDs...) {
		role := "member"
		if userID == input.CreatedBy {
			role = "owner"
		}
		member, err := scanChatMember(tx.QueryRow(ctx, `
			INSERT INTO chat_members(chat_id,user_id,role,joined_at,visible_from_seq) VALUES($1,$2,$3,$4,0)
			RETURNING chat_id,user_id,role,joined_at,left_at,visible_from_seq,last_read_seq`, chat.ID, userID, role, input.CreatedAt))
		if err != nil {
			return domain.ChatWithMembers{}, fmt.Errorf("create group member: %w", err)
		}
		members = append(members, member)
	}
	if err = tx.Commit(ctx); err != nil {
		return domain.ChatWithMembers{}, err
	}
	return domain.ChatWithMembers{Chat: chat, Members: members}, nil
}

func (s *Store) AddChatMember(ctx context.Context, chatID, userID, actorID string, role domain.ChatMemberRole, at time.Time) error {
	var seq int64
	if err := s.pool.QueryRow(ctx, `SELECT last_seq FROM chat_counters WHERE chat_id=$1`, chatID).Scan(&seq); err != nil {
		return fmt.Errorf("load chat sequence: %w", err)
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO chat_members(chat_id,user_id,role,joined_at,visible_from_seq) VALUES($1,$2,$3,$4,$5)
		ON CONFLICT(chat_id,user_id) DO UPDATE SET role=EXCLUDED.role,joined_at=EXCLUDED.joined_at,left_at=NULL,visible_from_seq=EXCLUDED.visible_from_seq,last_read_seq=0
	`, chatID, userID, string(role), at, seq+1)
	if err != nil {
		return fmt.Errorf("add chat member: %w", err)
	}
	return nil
}

func (s *Store) RemoveChatMember(ctx context.Context, chatID, userID string, at time.Time) error {
	tag, err := s.pool.Exec(ctx, `UPDATE chat_members SET left_at=$3 WHERE chat_id=$1 AND user_id=$2 AND left_at IS NULL`, chatID, userID, at)
	if err != nil {
		return fmt.Errorf("remove chat member: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotChatMember
	}
	return nil
}

func (s *Store) ChangeChatMemberRole(ctx context.Context, chatID, userID string, role domain.ChatMemberRole) error {
	tag, err := s.pool.Exec(ctx, `UPDATE chat_members SET role=$3 WHERE chat_id=$1 AND user_id=$2 AND left_at IS NULL`, chatID, userID, string(role))
	if err != nil {
		return fmt.Errorf("change chat member role: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotChatMember
	}
	return nil
}
