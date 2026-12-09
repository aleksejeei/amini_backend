package security

import (
	"errors"
	"fmt"
	"time"

	"amini/internal/domain"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

var _ domain.AccessTokenProvider = (*JWTAccessTokenService)(nil)

type JWTAccessTokenService struct {
	secret []byte
	ttl    time.Duration
	issuer string
}

type accessTokenJWTClaims struct {
	DeviceID  string `json:"did"`
	SessionID string `json:"sid"`
	jwt.RegisteredClaims
}

func NewJWTAccessTokenService(secret string, ttl time.Duration) *JWTAccessTokenService {
	return &JWTAccessTokenService{
		secret: []byte(secret),
		ttl:    ttl,
		issuer: "amini-backend",
	}
}

func (s *JWTAccessTokenService) Issue(userID, sessionID, deviceID string) (domain.AuthToken, error) {
	now := time.Now().UTC()
	expiresAt := now.Add(s.ttl)
	claims := accessTokenJWTClaims{
		DeviceID:  deviceID,
		SessionID: sessionID,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			ID:        uuid.NewString(),
			Issuer:    s.issuer,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(s.secret)
	if err != nil {
		return domain.AuthToken{}, fmt.Errorf("sign access token: %w", err)
	}

	return domain.AuthToken{
		Token:     signed,
		TokenType: "Bearer",
		ExpiresAt: expiresAt,
	}, nil
}

func (s *JWTAccessTokenService) Parse(tokenString string) (domain.AccessTokenClaims, error) {
	claims := &accessTokenJWTClaims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (any, error) {
		if token.Method != jwt.SigningMethodHS256 {
			return nil, fmt.Errorf("unexpected signing method: %s", token.Method.Alg())
		}
		return s.secret, nil
	}, jwt.WithIssuer(s.issuer))
	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) {
			return domain.AccessTokenClaims{}, domain.ErrTokenExpired
		}
		return domain.AccessTokenClaims{}, domain.ErrInvalidToken
	}
	if !token.Valid || claims.Subject == "" || claims.SessionID == "" || claims.DeviceID == "" || claims.ID == "" {
		return domain.AccessTokenClaims{}, domain.ErrInvalidToken
	}

	var issuedAt, expiresAt time.Time
	if claims.IssuedAt != nil {
		issuedAt = claims.IssuedAt.Time
	}
	if claims.ExpiresAt != nil {
		expiresAt = claims.ExpiresAt.Time
	}
	return domain.AccessTokenClaims{
		UserID:    claims.Subject,
		DeviceID:  claims.DeviceID,
		SessionID: claims.SessionID,
		TokenID:   claims.ID,
		IssuedAt:  issuedAt,
		ExpiresAt: expiresAt,
	}, nil
}
