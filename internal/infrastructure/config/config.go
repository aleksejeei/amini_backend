package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	Env               string
	HTTPAddr          string
	DatabaseURL       string
	JWTSecret         string
	JWTTTL            time.Duration
	AllowedOrigins    []string
	WSMaxMessageBytes int64
}

func Load() (Config, error) {
	_ = godotenv.Load()

	cfg := Config{
		Env:               getEnv("APP_ENV", "development"),
		HTTPAddr:          getEnv("HTTP_ADDR", ":8080"),
		DatabaseURL:       getEnv("DATABASE_URL", "postgres://amini:amini@localhost:5433/amini?sslmode=disable"),
		JWTSecret:         getEnv("JWT_SECRET", "dev-only-secret-change-me"),
		JWTTTL:            72 * time.Hour,
		AllowedOrigins:    splitCSV(firstEnv("ALLOWED_ORIGINS", "WS_ALLOWED_ORIGINS")),
		WSMaxMessageBytes: 64 * 1024,
	}

	if rawTTL := os.Getenv("JWT_TTL"); rawTTL != "" {
		ttl, err := time.ParseDuration(rawTTL)
		if err != nil {
			return Config{}, fmt.Errorf("parse JWT_TTL: %w", err)
		}
		if ttl <= 0 {
			return Config{}, errors.New("JWT_TTL must be positive")
		}
		cfg.JWTTTL = ttl
	}

	if rawLimit := os.Getenv("WS_MAX_MESSAGE_BYTES"); rawLimit != "" {
		limit, err := strconv.ParseInt(rawLimit, 10, 64)
		if err != nil || limit <= 0 {
			return Config{}, errors.New("WS_MAX_MESSAGE_BYTES must be a positive integer")
		}
		cfg.WSMaxMessageBytes = limit
	}

	if strings.EqualFold(cfg.Env, "production") && cfg.JWTSecret == "dev-only-secret-change-me" {
		return Config{}, errors.New("JWT_SECRET must be set in production")
	}

	return cfg, nil
}

func getEnv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func firstEnv(keys ...string) string {
	for _, key := range keys {
		if value := os.Getenv(key); value != "" {
			return value
		}
	}
	return ""
}

func splitCSV(value string) []string {
	if value == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			result = append(result, part)
		}
	}
	return result
}
