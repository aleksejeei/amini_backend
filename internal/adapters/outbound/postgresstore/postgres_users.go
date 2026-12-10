package postgresstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"amini/internal/domain"

	"github.com/jackc/pgx/v5"
)

type rowScanner interface {
	Scan(dest ...any) error
}

const userColumns = `id::text, username, username_normalized, status, role, consent_policy_version, consent_at, created_at, updated_at`

func scanUser(scanner rowScanner) (domain.User, error) {
	var user domain.User
	var status, role string
	err := scanner.Scan(
		&user.ID,
		&user.Username,
		&user.UsernameNormalized,
		&status,
		&role,
		&user.ConsentPolicyVersion,
		&user.ConsentAt,
		&user.CreatedAt,
		&user.UpdatedAt,
	)
	user.Status = domain.UserStatus(status)
	user.Role = domain.UserRole(role)
	return user, err
}

func (s *Store) CreateUser(ctx context.Context, input domain.CreateUserInput) (domain.User, error) {
	user, err := scanUser(s.pool.QueryRow(ctx, `
		INSERT INTO users (id, username, username_normalized, password_hash, consent_policy_version, consent_at)
		VALUES ($1::uuid, $2, $3, $4, $5, $6)
		RETURNING `+userColumns,
		input.ID,
		input.Username,
		input.UsernameNormalized,
		input.PasswordHash,
		input.ConsentPolicyVersion,
		input.ConsentAt,
	))
	if err != nil {
		if isUniqueViolation(err) {
			return domain.User{}, domain.ErrDuplicateUsername
		}
		return domain.User{}, fmt.Errorf("create user: %w", err)
	}
	return user, nil
}

func (s *Store) GetAuthUserByUsername(ctx context.Context, usernameNormalized string) (domain.AuthUser, error) {
	var authUser domain.AuthUser
	var status, role string
	err := s.pool.QueryRow(ctx, `
		SELECT `+userColumns+`, password_hash
		FROM users
		WHERE username_normalized = $1
	`, usernameNormalized).Scan(
		&authUser.ID,
		&authUser.Username,
		&authUser.UsernameNormalized,
		&status,
		&role,
		&authUser.ConsentPolicyVersion,
		&authUser.ConsentAt,
		&authUser.CreatedAt,
		&authUser.UpdatedAt,
		&authUser.PasswordHash,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AuthUser{}, domain.ErrUserNotFound
		}
		return domain.AuthUser{}, fmt.Errorf("get user by username: %w", err)
	}
	authUser.Status = domain.UserStatus(status)
	authUser.Role = domain.UserRole(role)
	return authUser, nil
}

func (s *Store) GetUserByID(ctx context.Context, userID string) (domain.User, error) {
	user, err := scanUser(s.pool.QueryRow(ctx, `
		SELECT `+userColumns+`
		FROM users
		WHERE id = $1::uuid
	`, userID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.User{}, domain.ErrUserNotFound
		}
		return domain.User{}, fmt.Errorf("get user by id: %w", err)
	}
	return user, nil
}

func (s *Store) SearchUsers(ctx context.Context, usernamePrefixNormalized, cursorNormalized string, limit int) ([]domain.User, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+userColumns+`
		FROM users
		WHERE status = 'active'
		  AND ($1 = '' OR starts_with(username_normalized, $1))
		  AND ($2 = '' OR username_normalized > $2)
		ORDER BY username_normalized, id
		LIMIT $3
	`, usernamePrefixNormalized, cursorNormalized, limit)
	if err != nil {
		return nil, fmt.Errorf("search users: %w", err)
	}
	defer rows.Close()

	users := make([]domain.User, 0, limit)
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

func (s *Store) UpdatePasswordAndRevokeSessions(ctx context.Context, userID, passwordHash, revokeReason string, revokedAt time.Time) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin password update transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	commandTag, err := tx.Exec(ctx, `
		UPDATE users
		SET password_hash = $2,
		    updated_at = now()
		WHERE id = $1::uuid AND status <> 'deleted'
	`, userID, passwordHash)
	if err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	if commandTag.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	if err := revokeSessionsForUserTx(ctx, tx, userID, revokeReason, revokedAt); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit password update: %w", err)
	}
	return nil
}
