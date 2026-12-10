package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

const MaxFileBytes int64 = 25 * 1024 * 1024

type Config struct {
	Env                    string
	HTTPAddr               string
	DatabaseURL            string
	JWTSecret              string
	AccessTTL              time.Duration
	RefreshTTL             time.Duration
	SessionAbsoluteTTL     time.Duration
	Argon2MemoryKIB        uint32
	Argon2Iterations       uint32
	Argon2Parallelism      uint8
	PasswordDenylist       []string
	CookieSecure           bool
	AllowedOrigins         []string
	RegistrationRateLimit  int
	RegistrationWindow     time.Duration
	HTTPRateLimit          int
	HTTPRateWindow         time.Duration
	LoginMaxAttempts       int
	LoginWindow            time.Duration
	LoginLockout           time.Duration
	TrustProxyHeaders      bool
	WSAuthTimeout          time.Duration
	MaxJSONBodyBytes       int64
	MetricsAllowedCIDRs    []string
	AdminBootstrapUsername string
	MessageRetention       time.Duration
	DeviceEventRetention   time.Duration
	SessionRetentionGrace  time.Duration
	FileRetention          time.Duration
	FileStorageDir         string
	FileMaxBytes           int64
	FileAllowedTypes       []string
	KeyBackupMaxBytes      int64
	PushEnabled            bool
	VAPIDPublicKey         string
	VAPIDPrivateKey        string
	VAPIDSubject           string
}

func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("load .env: %w", err)
	}

	retentionDays := 365
	cfg := Config{
		Env:                    getEnv("APP_ENV", "development"),
		HTTPAddr:               getEnv("HTTP_ADDR", ":8000"),
		DatabaseURL:            firstEnv("DATABASE_URL", "DB_DSN"),
		JWTSecret:              getEnv("JWT_SECRET", "dev-only-secret-change-me"),
		AccessTTL:              15 * time.Minute,
		RefreshTTL:             14 * 24 * time.Hour,
		SessionAbsoluteTTL:     30 * 24 * time.Hour,
		Argon2MemoryKIB:        64 * 1024,
		Argon2Iterations:       3,
		Argon2Parallelism:      2,
		PasswordDenylist:       splitCSV(os.Getenv("PASSWORD_DENYLIST")),
		CookieSecure:           strings.EqualFold(getEnv("APP_ENV", "development"), "production"),
		AllowedOrigins:         splitCSV(os.Getenv("ALLOWED_ORIGINS")),
		RegistrationRateLimit:  10,
		RegistrationWindow:     time.Hour,
		HTTPRateLimit:          300,
		HTTPRateWindow:         time.Minute,
		LoginMaxAttempts:       5,
		LoginWindow:            15 * time.Minute,
		LoginLockout:           15 * time.Minute,
		TrustProxyHeaders:      false,
		WSAuthTimeout:          5 * time.Second,
		MaxJSONBodyBytes:       1 << 20,
		MetricsAllowedCIDRs:    splitCSV(os.Getenv("METRICS_ALLOWED_CIDRS")),
		AdminBootstrapUsername: strings.TrimSpace(os.Getenv("ADMIN_BOOTSTRAP_USERNAME")),
		DeviceEventRetention:   30 * 24 * time.Hour,
		SessionRetentionGrace:  30 * 24 * time.Hour,
		FileRetention:          30 * 24 * time.Hour,
		FileStorageDir:         getEnv("FILE_STORAGE_DIR", "./data/files"),
		FileMaxBytes:           MaxFileBytes,
		FileAllowedTypes:       defaultFileAllowedTypes(),
		KeyBackupMaxBytes:      64 * 1024,
		VAPIDPublicKey:         strings.TrimSpace(os.Getenv("VAPID_PUBLIC_KEY")),
		VAPIDPrivateKey:        strings.TrimSpace(os.Getenv("VAPID_PRIVATE_KEY")),
		VAPIDSubject:           strings.TrimSpace(os.Getenv("VAPID_SUBJECT")),
	}
	if cfg.DatabaseURL == "" {
		cfg.DatabaseURL = "postgres://amini:amini@localhost:5433/amini?sslmode=disable"
	}

	var err error
	if cfg.AccessTTL, err = durationEnv("ACCESS_TTL", cfg.AccessTTL); err != nil {
		return Config{}, err
	}
	if cfg.RefreshTTL, err = durationEnv("REFRESH_TTL", cfg.RefreshTTL); err != nil {
		return Config{}, err
	}
	if cfg.SessionAbsoluteTTL, err = durationEnv("SESSION_ABSOLUTE_TTL", cfg.SessionAbsoluteTTL); err != nil {
		return Config{}, err
	}
	if cfg.RegistrationWindow, err = durationEnv("REGISTRATION_WINDOW", cfg.RegistrationWindow); err != nil {
		return Config{}, err
	}
	if cfg.LoginWindow, err = durationEnv("LOGIN_WINDOW", cfg.LoginWindow); err != nil {
		return Config{}, err
	}
	if cfg.LoginLockout, err = durationEnv("LOGIN_LOCKOUT", cfg.LoginLockout); err != nil {
		return Config{}, err
	}
	if cfg.WSAuthTimeout, err = durationEnv("WS_AUTH_TIMEOUT", cfg.WSAuthTimeout); err != nil {
		return Config{}, err
	}
	if cfg.Argon2MemoryKIB, err = uint32Env("ARGON2_MEMORY_KIB", cfg.Argon2MemoryKIB); err != nil {
		return Config{}, err
	}
	if cfg.Argon2Iterations, err = uint32Env("ARGON2_ITERATIONS", cfg.Argon2Iterations); err != nil {
		return Config{}, err
	}
	parallelism, err := uint32Env("ARGON2_PARALLELISM", uint32(cfg.Argon2Parallelism))
	if err != nil {
		return Config{}, err
	}
	if parallelism == 0 || parallelism > 16 {
		return Config{}, errors.New("ARGON2_PARALLELISM must be between 1 and 16")
	}
	cfg.Argon2Parallelism = uint8(parallelism)
	if cfg.RegistrationRateLimit, err = intEnv("REGISTRATION_RATE_LIMIT", cfg.RegistrationRateLimit); err != nil {
		return Config{}, err
	}
	if cfg.HTTPRateLimit, err = intEnv("HTTP_RATE_LIMIT", cfg.HTTPRateLimit); err != nil {
		return Config{}, err
	}
	if cfg.HTTPRateWindow, err = durationEnv("HTTP_RATE_WINDOW", cfg.HTTPRateWindow); err != nil {
		return Config{}, err
	}
	if cfg.LoginMaxAttempts, err = intEnv("LOGIN_MAX_ATTEMPTS", cfg.LoginMaxAttempts); err != nil {
		return Config{}, err
	}
	if retentionDays, err = intEnv("RETENTION_DAYS", retentionDays); err != nil {
		return Config{}, err
	}
	cfg.MessageRetention = time.Duration(retentionDays) * 24 * time.Hour
	if cfg.DeviceEventRetention, err = durationEnv("DEVICE_EVENT_RETENTION", cfg.DeviceEventRetention); err != nil {
		return Config{}, err
	}
	if cfg.SessionRetentionGrace, err = durationEnv("SESSION_RETENTION_GRACE", cfg.SessionRetentionGrace); err != nil {
		return Config{}, err
	}
	if cfg.MaxJSONBodyBytes, err = int64Env("MAX_JSON_BODY_BYTES", cfg.MaxJSONBodyBytes); err != nil {
		return Config{}, err
	}
	if cfg.FileRetention, err = durationEnv("FILE_RETENTION", cfg.FileRetention); err != nil {
		return Config{}, err
	}
	if cfg.FileMaxBytes, err = int64Env("FILE_MAX_BYTES", cfg.FileMaxBytes); err != nil {
		return Config{}, err
	}
	if cfg.KeyBackupMaxBytes, err = int64Env("KEY_BACKUP_MAX_BYTES", cfg.KeyBackupMaxBytes); err != nil {
		return Config{}, err
	}
	if value := splitCSV(os.Getenv("FILE_ALLOWED_TYPES")); len(value) > 0 {
		cfg.FileAllowedTypes = value
	}
	if cfg.CookieSecure, err = boolEnv("COOKIE_SECURE", cfg.CookieSecure); err != nil {
		return Config{}, err
	}
	if cfg.TrustProxyHeaders, err = boolEnv("TRUST_PROXY_HEADERS", cfg.TrustProxyHeaders); err != nil {
		return Config{}, err
	}
	if cfg.PushEnabled, err = boolEnv("PUSH_ENABLED", cfg.VAPIDPublicKey != "" && cfg.VAPIDPrivateKey != ""); err != nil {
		return Config{}, err
	}

	if !strings.EqualFold(cfg.Env, "development") && !strings.EqualFold(cfg.Env, "production") {
		return Config{}, errors.New("APP_ENV must be development or production")
	}
	if cfg.AccessTTL <= 0 || cfg.AccessTTL > 15*time.Minute {
		return Config{}, errors.New("ACCESS_TTL must be positive and not exceed 15m")
	}
	if cfg.RefreshTTL <= 0 || cfg.RefreshTTL > 30*24*time.Hour {
		return Config{}, errors.New("REFRESH_TTL must be positive and not exceed 30d")
	}
	if cfg.SessionAbsoluteTTL <= 0 || cfg.SessionAbsoluteTTL > 30*24*time.Hour {
		return Config{}, errors.New("SESSION_ABSOLUTE_TTL must be positive and not exceed 30d")
	}
	if cfg.Argon2MemoryKIB < 8*1024 {
		return Config{}, errors.New("ARGON2_MEMORY_KIB must be at least 8192")
	}
	if cfg.Argon2Iterations == 0 {
		return Config{}, errors.New("ARGON2_ITERATIONS must be positive")
	}
	if cfg.RegistrationRateLimit <= 0 || cfg.LoginMaxAttempts <= 0 || cfg.MaxJSONBodyBytes <= 0 || cfg.HTTPRateLimit <= 0 {
		return Config{}, errors.New("rate limits and body limits must be positive")
	}
	if len(cfg.MetricsAllowedCIDRs) == 0 {
		cfg.MetricsAllowedCIDRs = []string{"127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "::1/128", "fc00::/7"}
	}
	if cfg.RegistrationWindow <= 0 || cfg.LoginWindow <= 0 || cfg.LoginLockout <= 0 || cfg.WSAuthTimeout <= 0 || cfg.HTTPRateWindow <= 0 || cfg.MessageRetention <= 0 || cfg.DeviceEventRetention <= 0 || cfg.SessionRetentionGrace <= 0 || cfg.FileRetention <= 0 {
		return Config{}, errors.New("rate-limit windows, retention durations and WS_AUTH_TIMEOUT must be positive")
	}
	if retentionDays <= 0 || retentionDays > 3650 {
		return Config{}, errors.New("RETENTION_DAYS must be between 1 and 3650")
	}
	if cfg.FileMaxBytes <= 0 || cfg.FileMaxBytes > MaxFileBytes {
		return Config{}, fmt.Errorf("FILE_MAX_BYTES must be positive and not exceed %d", MaxFileBytes)
	}
	if cfg.KeyBackupMaxBytes <= 0 || cfg.KeyBackupMaxBytes > 1024*1024 {
		return Config{}, errors.New("KEY_BACKUP_MAX_BYTES must be positive and not exceed 1048576")
	}
	if strings.TrimSpace(cfg.FileStorageDir) == "" {
		return Config{}, errors.New("FILE_STORAGE_DIR must not be empty")
	}
	for _, fileType := range cfg.FileAllowedTypes {
		if !strings.Contains(fileType, "/") || strings.ContainsAny(fileType, " \t\r\n") {
			return Config{}, fmt.Errorf("FILE_ALLOWED_TYPES entry %q must be a MIME type", fileType)
		}
	}
	if cfg.PushEnabled {
		if cfg.VAPIDPublicKey == "" || cfg.VAPIDPrivateKey == "" {
			return Config{}, errors.New("VAPID_PUBLIC_KEY and VAPID_PRIVATE_KEY are required when PUSH_ENABLED=true")
		}
		if cfg.VAPIDSubject == "" || (!strings.HasPrefix(cfg.VAPIDSubject, "mailto:") && !strings.HasPrefix(cfg.VAPIDSubject, "https://")) {
			return Config{}, errors.New("VAPID_SUBJECT must start with mailto: or https:// when PUSH_ENABLED=true")
		}
	}

	if err := validateAllowedOrigins(cfg.AllowedOrigins, strings.EqualFold(cfg.Env, "production")); err != nil {
		return Config{}, err
	}

	for _, cidr := range cfg.MetricsAllowedCIDRs {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			return Config{}, fmt.Errorf("parse METRICS_ALLOWED_CIDRS entry %q: %w", cidr, err)
		}
		if strings.EqualFold(cfg.Env, "production") && network.IP.IsUnspecified() {
			return Config{}, errors.New("METRICS_ALLOWED_CIDRS must not contain 0.0.0.0/0 or ::/0 in production")
		}
	}

	if strings.EqualFold(cfg.Env, "production") {
		if firstEnv("DATABASE_URL", "DB_DSN") == "" {
			return Config{}, errors.New("DATABASE_URL must be explicitly set in production")
		}
		if len(cfg.AllowedOrigins) == 0 {
			return Config{}, errors.New("ALLOWED_ORIGINS must be explicitly set in production")
		}
		if cfg.JWTSecret == "dev-only-secret-change-me" || cfg.JWTSecret == "change-me-to-a-long-random-string" {
			return Config{}, errors.New("JWT_SECRET must be set to a unique secret in production")
		}
		if len(cfg.JWTSecret) < 32 {
			return Config{}, errors.New("JWT_SECRET must contain at least 32 bytes in production")
		}
		if !cfg.CookieSecure {
			return Config{}, errors.New("COOKIE_SECURE must be true in production")
		}
	}

	return cfg, nil
}

func defaultFileAllowedTypes() []string {
	return []string{
		"text/plain",
		"application/pdf",
		"image/png",
		"image/jpeg",
		"image/webp",
		"image/gif",
		"application/zip",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"application/vnd.openxmlformats-officedocument.presentationml.presentation",
	}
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

func durationEnv(key string, fallback time.Duration) (time.Duration, error) {
	value := os.Getenv(key)
	if value == "" {
		return fallback, nil
	}
	parsed, err := parseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", key, err)
	}
	return parsed, nil
}

func parseDuration(value string) (time.Duration, error) {
	if strings.HasSuffix(value, "d") {
		days, err := strconv.Atoi(strings.TrimSuffix(value, "d"))
		if err != nil || days <= 0 {
			return 0, fmt.Errorf("invalid day duration %q", value)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	return time.ParseDuration(value)
}

func intEnv(key string, fallback int) (int, error) {
	value := os.Getenv(key)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", key, err)
	}
	return parsed, nil
}

func int64Env(key string, fallback int64) (int64, error) {
	value := os.Getenv(key)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", key, err)
	}
	return parsed, nil
}

func uint32Env(key string, fallback uint32) (uint32, error) {
	value := os.Getenv(key)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseUint(value, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", key, err)
	}
	return uint32(parsed), nil
}

func boolEnv(key string, fallback bool) (bool, error) {
	value := os.Getenv(key)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("parse %s: %w", key, err)
	}
	return parsed, nil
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

func validateAllowedOrigins(origins []string, production bool) error {
	for _, value := range origins {
		if value == "*" {
			return errors.New("ALLOWED_ORIGINS must not contain wildcard *")
		}
		parsed, err := url.Parse(value)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return fmt.Errorf("ALLOWED_ORIGINS entry %q must be an absolute http(s) origin", value)
		}
		if parsed.Scheme != "http" && parsed.Scheme != "https" {
			return fmt.Errorf("ALLOWED_ORIGINS entry %q must use http or https", value)
		}
		if parsed.User != nil || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
			return fmt.Errorf("ALLOWED_ORIGINS entry %q must contain only scheme, host and optional port", value)
		}
		if production && parsed.Scheme != "https" {
			hostname := parsed.Hostname()
			if hostname != "localhost" && hostname != "127.0.0.1" && hostname != "::1" {
				return fmt.Errorf("ALLOWED_ORIGINS entry %q must use https in production", value)
			}
		}
	}
	return nil
}
