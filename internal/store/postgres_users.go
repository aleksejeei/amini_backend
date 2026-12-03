package store

import (
	"context"
	"errors"
	"fmt"

	"amini/internal/domain"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type rowScanner interface {
	Scan(dest ...any) error
}

func scanUser(scanner rowScanner) (domain.User, error) {
	var user domain.User
	err := scanner.Scan(
		&user.ID,
		&user.Username,
		&user.DisplayName,
		&user.PublicKey,
		&user.PublicKeyUpdatedAt,
		&user.CreatedAt,
	)
	return user, err
}

const userColumns = `id, username, display_name, public_key, public_key_updated_at, created_at`

func (s *PostgresStore) CreateUser(ctx context.Context, username, passwordHash, displayName string) (domain.User, error) {
	userID := uuid.NewString()
	user, err := scanUser(s.pool.QueryRow(ctx, `
		INSERT INTO users (id, username, password_hash, display_name)
		VALUES ($1, $2, $3, $4)
		RETURNING `+userColumns,
		userID, username, passwordHash, displayName,
	))
	if err != nil {
		if isUniqueViolation(err) {
			return domain.User{}, ErrDuplicateUsername
		}
		return domain.User{}, fmt.Errorf("create user: %w", err)
	}
	return user, nil
}

func (s *PostgresStore) GetAuthUserByUsername(ctx context.Context, username string) (domain.AuthUser, error) {
	var authUser domain.AuthUser
	err := s.pool.QueryRow(ctx, `
		SELECT id, username, display_name, public_key, public_key_updated_at, created_at, password_hash
		FROM users
		WHERE lower(username) = lower($1)
	`, username).Scan(
		&authUser.ID,
		&authUser.Username,
		&authUser.DisplayName,
		&authUser.PublicKey,
		&authUser.PublicKeyUpdatedAt,
		&authUser.CreatedAt,
		&authUser.PasswordHash,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AuthUser{}, ErrUserNotFound
		}
		return domain.AuthUser{}, fmt.Errorf("get user by username: %w", err)
	}
	return authUser, nil
}

func (s *PostgresStore) GetUserByID(ctx context.Context, userID string) (domain.User, error) {
	user, err := scanUser(s.pool.QueryRow(ctx, `
		SELECT `+userColumns+`
		FROM users
		WHERE id = $1
	`, userID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.User{}, ErrUserNotFound
		}
		return domain.User{}, fmt.Errorf("get user by id: %w", err)
	}
	return user, nil
}

func (s *PostgresStore) ListUsers(ctx context.Context, excludeUserID string) ([]domain.User, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+userColumns+`
		FROM users
		WHERE id <> $1
		ORDER BY lower(username)
	`, excludeUserID)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()

	users := make([]domain.User, 0)
	for rows.Next() {
		user, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate users: %w", err)
	}
	return users, nil
}

func (s *PostgresStore) SetUserPublicKey(ctx context.Context, userID, publicKey string) (domain.User, error) {
	user, err := scanUser(s.pool.QueryRow(ctx, `
		UPDATE users
		SET public_key = $2,
		    public_key_updated_at = now(),
		    updated_at = now()
		WHERE id = $1
		RETURNING `+userColumns,
		userID, publicKey,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.User{}, ErrUserNotFound
		}
		return domain.User{}, fmt.Errorf("set user public key: %w", err)
	}
	return user, nil
}
