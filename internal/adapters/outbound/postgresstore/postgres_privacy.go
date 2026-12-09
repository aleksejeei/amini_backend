package postgresstore

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"amini/internal/domain"

	"github.com/jackc/pgx/v5"
)

func (s *Store) ExportUserData(ctx context.Context, userID string) (map[string]any, error) {
	result := map[string]any{}
	var user string
	if err := s.pool.QueryRow(ctx, `SELECT json_build_object('id',id,'username',username,'status',status,'role',role,'consent_policy_version',consent_policy_version,'consent_at',consent_at,'created_at',created_at)::text FROM users WHERE id=$1`, userID).Scan(&user); err != nil {
		return nil, fmt.Errorf("export user: %w", err)
	}
	var devices, chats, messages string
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(json_agg(row_to_json(d))::text,'[]') FROM (SELECT id,name,public_key,key_algorithm,key_fingerprint,created_at,last_seen_at,revoked_at FROM devices WHERE user_id=$1 ORDER BY created_at)d`, userID).Scan(&devices); err != nil {
		return nil, fmt.Errorf("export devices: %w", err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(json_agg(row_to_json(c))::text,'[]') FROM (SELECT ch.id,ch.type,ch.title,ch.created_at,cm.role,cm.joined_at,cm.left_at,cm.visible_from_seq,cm.last_read_seq FROM chat_members cm JOIN chats ch ON ch.id=cm.chat_id WHERE cm.user_id=$1 ORDER BY cm.joined_at)c`, userID).Scan(&chats); err != nil {
		return nil, fmt.Errorf("export chats: %w", err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(json_agg(row_to_json(m))::text,'[]') FROM (SELECT id,chat_id,sender_device_id,client_msg_id,chat_seq,type,ciphertext,iv,mentions,created_at FROM messages WHERE sender_id=$1 ORDER BY created_at)m`, userID).Scan(&messages); err != nil {
		return nil, fmt.Errorf("export sent messages: %w", err)
	}
	result["user"] = jsonRaw(user)
	result["devices"] = jsonRaw(devices)
	result["chats"] = jsonRaw(chats)
	result["messages_sent"] = jsonRaw(messages)
	result["exported_at"] = time.Now().UTC()
	return result, nil
}

func jsonRaw(value string) any {
	if value == "" {
		return []any{}
	}
	var out any
	if err := json.Unmarshal([]byte(value), &out); err == nil {
		return out
	}
	return value
}

func (s *Store) DeleteUserNow(ctx context.Context, userID string, purgeAfter, at time.Time) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	anon := "deleted-" + userID
	tag, err := tx.Exec(ctx, `UPDATE users SET username=$2,username_normalized=$2,password_hash='',status='deleted',deleted_at=$3,updated_at=now() WHERE id=$1`, userID, anon, at)
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	if _, err = tx.Exec(ctx, `UPDATE devices SET revoked_at=COALESCE(revoked_at,$2),updated_at=now() WHERE user_id=$1`, userID, at); err != nil {
		return err
	}
	if err = revokeSessionsForUserTx(ctx, tx, userID, "user_deleted", at); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO deletion_requests(user_id,requested_at,purge_after) VALUES($1,$2,$3) ON CONFLICT(user_id) DO UPDATE SET purge_after=EXCLUDED.purge_after,status='pending',completed_at=NULL`, userID, at, purgeAfter); err != nil {
		return fmt.Errorf("create deletion request: %w", err)
	}
	return tx.Commit(ctx)
}
