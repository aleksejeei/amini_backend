package postgresstore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"amini/internal/domain"

	"github.com/jackc/pgx/v5"
)

func (s *Store) ExportUserData(ctx context.Context, userID string) (map[string]any, error) {
	result := map[string]any{}
	var user string
	if err := s.pool.QueryRow(ctx, `SELECT json_build_object('id',id,'username',username,'status',status,'role',role,'consent_policy_version',consent_policy_version,'consent_at',consent_at,'created_at',created_at)::text FROM users WHERE id=$1::uuid`, userID).Scan(&user); err != nil {
		return nil, fmt.Errorf("export user: %w", err)
	}
	var devices, chats, messages, files, pushSubscriptions, keyBackups string
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(json_agg(row_to_json(d))::text,'[]') FROM (SELECT id,name,pubkey,key_algorithm,fingerprint,created_at,last_seen_at,revoked_at FROM devices WHERE user_id=$1::uuid ORDER BY created_at)d`, userID).Scan(&devices); err != nil {
		return nil, fmt.Errorf("export devices: %w", err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(json_agg(row_to_json(c))::text,'[]') FROM (SELECT ch.id,ch.type,ch.title,ch.created_at,cm.role,cm.joined_at,cm.left_at,cm.visible_from_seq,cm.last_read_seq FROM chat_members cm JOIN chats ch ON ch.id=cm.chat_id WHERE cm.user_id=$1::uuid ORDER BY cm.joined_at)c`, userID).Scan(&chats); err != nil {
		return nil, fmt.Errorf("export chats: %w", err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(json_agg(row_to_json(m))::text,'[]') FROM (SELECT id,chat_id,sender_device_id,client_msg_id,seq,type,data,iv,mentions,created_at FROM messages WHERE sender_id=$1::uuid ORDER BY created_at)m`, userID).Scan(&messages); err != nil {
		return nil, fmt.Errorf("export sent messages: %w", err)
	}
	result["user"] = jsonRaw(user)
	result["devices"] = jsonRaw(devices)
	result["chats"] = jsonRaw(chats)
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(json_agg(row_to_json(f))::text,'[]') FROM (SELECT id,chat_id,size,created_at FROM files WHERE owner_id=$1::uuid ORDER BY created_at)f`, userID).Scan(&files); err != nil {
		return nil, fmt.Errorf("export files: %w", err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(json_agg(row_to_json(p))::text,'[]') FROM (SELECT id,device_id,created_at,updated_at FROM push_subscriptions WHERE user_id=$1::uuid ORDER BY created_at)p`, userID).Scan(&pushSubscriptions); err != nil {
		return nil, fmt.Errorf("export push subscriptions: %w", err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(json_agg(row_to_json(k))::text,'[]') FROM (SELECT device_id,octet_length(encrypted_blob) AS encrypted_size,created_at,updated_at FROM key_backups WHERE user_id=$1::uuid ORDER BY created_at)k`, userID).Scan(&keyBackups); err != nil {
		return nil, fmt.Errorf("export key backups: %w", err)
	}
	result["messages_sent"] = jsonRaw(messages)
	result["files"] = jsonRaw(files)
	result["push_subscriptions"] = jsonRaw(pushSubscriptions)
	result["key_backups"] = jsonRaw(keyBackups)
	result["exported_at"] = time.Now().UTC().UnixMilli()
	return normalizeExportTimes(result).(map[string]any), nil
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

func normalizeExportTimes(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			if strings.HasSuffix(key, "_at") {
				switch timeValue := child.(type) {
				case time.Time:
					typed[key] = timeValue.UTC().UnixMilli()
					continue
				case string:
					if parsed, err := time.Parse(time.RFC3339Nano, timeValue); err == nil {
						typed[key] = parsed.UTC().UnixMilli()
						continue
					}
				}
			}
			typed[key] = normalizeExportTimes(child)
		}
		return typed
	case []any:
		for index, child := range typed {
			typed[index] = normalizeExportTimes(child)
		}
		return typed
	default:
		return value
	}
}

func (s *Store) DeleteUserNow(ctx context.Context, userID string, purgeAfter, at time.Time) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	anon := "deleted-" + userID
	tag, err := tx.Exec(ctx, `UPDATE users SET username=$2,username_normalized=$2,password_hash='',status='deleted',deleted_at=$3,updated_at=now() WHERE id=$1::uuid`, userID, anon, at)
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	if _, err = tx.Exec(ctx, `UPDATE devices SET revoked_at=COALESCE(revoked_at,$2),updated_at=now() WHERE user_id=$1::uuid`, userID, at); err != nil {
		return err
	}
	if err = revokeSessionsForUserTx(ctx, tx, userID, "user_deleted", at); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM push_subscriptions WHERE user_id=$1::uuid`, userID); err != nil {
		return fmt.Errorf("delete user push subscriptions: %w", err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO deletion_requests(user_id,requested_at,purge_after) VALUES($1::uuid,$2,$3) ON CONFLICT(user_id) DO UPDATE SET purge_after=EXCLUDED.purge_after,status='pending',completed_at=NULL`, userID, at, purgeAfter); err != nil {
		return fmt.Errorf("create deletion request: %w", err)
	}
	return tx.Commit(ctx)
}
