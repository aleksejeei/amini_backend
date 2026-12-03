package application

import (
	"context"
	"strings"

	"amini/internal/domain"
)

type UserService struct {
	users    domain.UserRepository
	realtime domain.RealtimePublisher
}

type SetPublicKeyInput struct {
	UserID           string
	PublicKey        string
	ExcludeSessionID string
}

func NewUserService(users domain.UserRepository, realtime domain.RealtimePublisher) *UserService {
	return &UserService{
		users:    users,
		realtime: realtime,
	}
}

func (s *UserService) ListUsers(ctx context.Context, excludeUserID string) ([]domain.User, error) {
	return s.users.ListUsers(ctx, excludeUserID)
}

func (s *UserService) SetPublicKey(ctx context.Context, input SetPublicKeyInput) (domain.User, error) {
	input.PublicKey = strings.TrimSpace(input.PublicKey)
	if input.PublicKey == "" {
		return domain.User{}, domain.NewValidationError("public_key", "public_key is required")
	}
	if len(input.PublicKey) > 16384 {
		return domain.User{}, domain.NewValidationError("public_key", "public_key is too long")
	}

	user, err := s.users.SetUserPublicKey(ctx, input.UserID, input.PublicKey)
	if err != nil {
		return domain.User{}, err
	}
	s.realtime.PublishPublicKeyUpdated(user, input.ExcludeSessionID)
	return user, nil
}

func (s *UserService) GetPublicKey(ctx context.Context, userID string) (domain.User, error) {
	if err := ValidateUUID(userID, "user_id"); err != nil {
		return domain.User{}, err
	}
	return s.users.GetUserByID(ctx, userID)
}
