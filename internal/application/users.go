package application

import (
	"context"
	"strings"

	"amini/internal/domain"
)

type UserService struct {
	users    domain.UserRepository
	presence domain.PresenceProvider
}

func NewUserService(users domain.UserRepository, presence ...domain.PresenceProvider) *UserService {
	service := &UserService{users: users}
	if len(presence) > 0 {
		service.presence = presence[0]
	}
	return service
}

func (s *UserService) SetPresenceProvider(presence domain.PresenceProvider) {
	s.presence = presence
}

func (s *UserService) SearchUsers(ctx context.Context, query, cursor string, limit int) ([]domain.UserWithPresence, error) {
	query = normalizeUsername(strings.TrimSpace(query))
	users, err := s.users.SearchUsers(ctx, query, cursor, limit)
	if err != nil {
		return nil, err
	}
	online := s.onlineSet()
	result := make([]domain.UserWithPresence, 0, len(users))
	for _, user := range users {
		_, isOnline := online[user.ID]
		result = append(result, domain.UserWithPresence{User: user, Online: isOnline})
	}
	return result, nil
}

func (s *UserService) GetUser(ctx context.Context, userID string) (domain.UserWithPresence, error) {
	if err := validateUUID(userID, "user_id"); err != nil {
		return domain.UserWithPresence{}, err
	}
	user, err := s.users.GetUserByID(ctx, userID)
	if err != nil {
		return domain.UserWithPresence{}, err
	}
	_, online := s.onlineSet()[user.ID]
	return domain.UserWithPresence{User: user, Online: online}, nil
}

func (s *UserService) onlineSet() map[string]struct{} {
	result := make(map[string]struct{})
	if s.presence == nil {
		return result
	}
	for _, userID := range s.presence.OnlineUsers() {
		result[userID] = struct{}{}
	}
	return result
}
