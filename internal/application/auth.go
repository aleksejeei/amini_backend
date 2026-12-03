package application

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"amini/internal/domain"
)

type AuthService struct {
	users     domain.UserRepository
	passwords domain.PasswordHasher
	tokens    domain.TokenProvider
}

type RegisterInput struct {
	Username    string
	Password    string
	DisplayName string
}

type LoginInput struct {
	Username string
	Password string
}

type AuthResult struct {
	User  domain.User
	Token domain.AuthToken
}

func NewAuthService(users domain.UserRepository, passwords domain.PasswordHasher, tokens domain.TokenProvider) *AuthService {
	return &AuthService{
		users:     users,
		passwords: passwords,
		tokens:    tokens,
	}
}

func (s *AuthService) Register(ctx context.Context, input RegisterInput) (AuthResult, error) {
	input.Username = strings.TrimSpace(input.Username)
	if err := validateUsername(input.Username); err != nil {
		return AuthResult{}, err
	}
	if err := validatePassword(input.Password); err != nil {
		return AuthResult{}, err
	}
	displayName, err := normalizeDisplayName(input.DisplayName, input.Username)
	if err != nil {
		return AuthResult{}, err
	}

	passwordHash, err := s.passwords.Hash(input.Password)
	if err != nil {
		return AuthResult{}, fmt.Errorf("hash password: %w", err)
	}
	user, err := s.users.CreateUser(ctx, input.Username, passwordHash, displayName)
	if err != nil {
		return AuthResult{}, err
	}
	token, err := s.tokens.Issue(user.ID)
	if err != nil {
		return AuthResult{}, err
	}
	return AuthResult{User: user, Token: token}, nil
}

func (s *AuthService) Login(ctx context.Context, input LoginInput) (AuthResult, error) {
	input.Username = strings.TrimSpace(input.Username)
	if input.Username == "" || input.Password == "" {
		return AuthResult{}, domain.NewValidationError("credentials", "username and password are required")
	}

	authUser, err := s.users.GetAuthUserByUsername(ctx, input.Username)
	if err != nil {
		return AuthResult{}, err
	}
	if !s.passwords.Compare(authUser.PasswordHash, input.Password) {
		return AuthResult{}, domain.ErrInvalidPassword
	}

	token, err := s.tokens.Issue(authUser.ID)
	if err != nil {
		return AuthResult{}, err
	}
	return AuthResult{User: authUser.User, Token: token}, nil
}

func (s *AuthService) AuthenticateToken(ctx context.Context, token string) (domain.User, error) {
	userID, err := s.tokens.Parse(token)
	if err != nil {
		return domain.User{}, domain.ErrInvalidToken
	}
	user, err := s.users.GetUserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrUserNotFound) {
			return domain.User{}, domain.ErrTokenUserNotFound
		}
		return domain.User{}, err
	}
	return user, nil
}
