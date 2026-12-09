package postgresstore

import (
	"context"
	"errors"

	"amini/internal/domain"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	_ domain.UserRepository         = (*Store)(nil)
	_ domain.DeviceRepository       = (*Store)(nil)
	_ domain.SessionRepository      = (*Store)(nil)
	_ domain.LoginAttemptRepository = (*Store)(nil)
	_ domain.AuditRepository        = (*Store)(nil)
	_ domain.ChatRepository         = (*Store)(nil)
	_ domain.MessageRepository      = (*Store)(nil)
	_ domain.SyncEventRepository    = (*Store)(nil)
	_ domain.PrivacyRepository      = (*Store)(nil)
	_ domain.RetentionRepository    = (*Store)(nil)
	_ domain.AdminRepository        = (*Store)(nil)
)

type Store struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
