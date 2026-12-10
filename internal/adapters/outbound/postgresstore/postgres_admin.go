package postgresstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"amini/internal/domain"

	"github.com/jackc/pgx/v5"
)

func (s *Store) ListUsersAdmin(ctx context.Context, limit int) ([]domain.AdminUser, error) {
	rows, err := s.pool.Query(ctx, `SELECT id::text,username,username_normalized,status,role,consent_policy_version,consent_at,created_at,updated_at,deleted_at FROM users ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.AdminUser{}
	for rows.Next() {
		var u domain.AdminUser
		var st, ro string
		if err := rows.Scan(&u.ID, &u.Username, &u.UsernameNormalized, &st, &ro, &u.ConsentPolicyVersion, &u.ConsentAt, &u.CreatedAt, &u.UpdatedAt, &u.DeletedAt); err != nil {
			return nil, err
		}
		u.Status = domain.UserStatus(st)
		u.Role = domain.UserRole(ro)
		out = append(out, u)
	}
	return out, rows.Err()
}
func (s *Store) SetUserStatus(ctx context.Context, userID string, status domain.UserStatus, at time.Time) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `UPDATE users SET status=$2,updated_at=now() WHERE id=$1::uuid`, userID, string(status))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	if status != domain.UserStatusActive {
		if err = revokeSessionsForUserTx(ctx, tx, userID, "admin_"+string(status), at); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
func (s *Store) ListAuditEvents(ctx context.Context, filter domain.AuditFilter) ([]domain.AuditLogEntry, error) {
	where := []string{"1=1"}
	args := make([]any, 0, 8)
	add := func(condition string, value any) {
		args = append(args, value)
		where = append(where, fmt.Sprintf(condition, len(args)))
	}
	if filter.ActorUserID != "" {
		add("actor_user_id = $%d", filter.ActorUserID)
	}
	if filter.EventType != "" {
		add("event_type = $%d", filter.EventType)
	}
	if filter.ObjectType != "" {
		add("object_type = $%d", filter.ObjectType)
	}
	if filter.ObjectID != "" {
		add("object_id = $%d", filter.ObjectID)
	}
	if filter.RequestID != "" {
		add("request_id = $%d", filter.RequestID)
	}
	if filter.From != nil {
		add("occurred_at >= $%d", *filter.From)
	}
	if filter.Until != nil {
		add("occurred_at <= $%d", *filter.Until)
	}
	if filter.BeforeSeq > 0 {
		add("entry_sequence < $%d", filter.BeforeSeq)
	}
	if filter.Limit <= 0 || filter.Limit > 500 {
		filter.Limit = 200
	}
	args = append(args, filter.Limit)

	rows, err := s.pool.Query(ctx, `
		SELECT entry_sequence,occurred_at,event_type,coalesce(object_type,''),coalesce(object_id,''),result,coalesce(request_id,''),metadata,entry_hash
		FROM audit_log
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY entry_sequence DESC
		LIMIT $`+fmt.Sprint(len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.AuditLogEntry{}
	for rows.Next() {
		var e domain.AuditLogEntry
		var meta []byte
		if err := rows.Scan(&e.Sequence, &e.OccurredAt, &e.EventType, &e.ObjectType, &e.ObjectID, &e.Result, &e.RequestID, &meta, &e.EntryHash); err != nil {
			return nil, err
		}
		e.Metadata = json.RawMessage(meta)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) VerifyAuditChain(ctx context.Context) (bool, int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT entry_sequence,occurred_at,actor_user_id::text,actor_device_id::text,event_type,coalesce(object_type,''),coalesce(object_id,''),result,coalesce(source_ip,''),coalesce(user_agent,''),coalesce(request_id,''),metadata,previous_hash,entry_hash FROM audit_log ORDER BY entry_sequence`)
	if err != nil {
		return false, 0, err
	}
	defer rows.Close()
	prev := stringRepeatZero()
	count := int64(0)
	for rows.Next() {
		var in domain.AuditEventInput
		var actorUserID, actorDeviceID sql.NullString
		var seq int64
		var occurred time.Time
		var meta []byte
		var ph, eh string
		if err := rows.Scan(&seq, &occurred, &actorUserID, &actorDeviceID, &in.EventType, &in.ObjectType, &in.ObjectID, &in.Result, &in.SourceIP, &in.UserAgent, &in.RequestID, &meta, &ph, &eh); err != nil {
			return false, count, err
		}
		if actorUserID.Valid {
			value := actorUserID.String
			in.ActorUserID = &value
		}
		if actorDeviceID.Valid {
			value := actorDeviceID.String
			in.ActorDeviceID = &value
		}
		if ph != prev || computeAuditEntryHash(prev, seq, occurred, in, meta) != eh {
			return false, seq, nil
		}
		prev = eh
		count = seq
	}
	return true, count, rows.Err()
}
func stringRepeatZero() string {
	return "0000000000000000000000000000000000000000000000000000000000000000"
}

func (s *Store) PromoteBootstrapAdmin(ctx context.Context, username string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE users SET role='admin',updated_at=now() WHERE username_normalized=lower(trim($1)) AND role<>'admin' AND status='active'`, username)
	if err != nil {
		return false, fmt.Errorf("promote bootstrap admin: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}
