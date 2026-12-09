package application

import (
	"context"
	"strings"

	"amini/internal/domain"
)

type UserService struct {
	users domain.UserRepository
}

func NewUserService(users domain.UserRepository) *UserService {
	return &UserService{users: users}
}

func (s *UserService) SearchUsers(ctx context.Context, query, cursor string, limit int) ([]domain.User, error) {
	query = normalizeUsername(strings.TrimSpace(query))
	return s.users.SearchUsers(ctx, query, cursor, limit)
}

func (s *UserService) GetUser(ctx context.Context, userID string) (domain.User, error) {
	if err := validateUUID(userID, "user_id"); err != nil {
		return domain.User{}, err
	}
	return s.users.GetUserByID(ctx, userID)
}
