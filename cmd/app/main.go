package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"amini/internal/adapters/inbound/httpapi"
	"amini/internal/adapters/inbound/origin"
	websocketadapter "amini/internal/adapters/inbound/websocket"
	"amini/internal/adapters/outbound/postgresstore"
	"amini/internal/adapters/outbound/security"
	"amini/internal/application"
	"amini/internal/domain"
	"amini/internal/infrastructure/config"
	"amini/internal/infrastructure/logging"
	"amini/internal/infrastructure/postgres"
)

func main() {
	logger := logging.New()
	if err := run(context.Background(), logger); err != nil {
		logger.Error("application failed", slog.Any("error", err))
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if cfg.JWTSecret == "dev-only-secret-change-me" {
		logger.Warn("using development JWT secret; set JWT_SECRET before deployment")
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := postgres.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	defer pool.Close()

	if err := postgres.Migrate(ctx, pool); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}

	repository := postgresstore.New(pool)
	passwordHasher := security.NewArgon2idPasswordHasher(cfg.Argon2MemoryKIB, cfg.Argon2Iterations, cfg.Argon2Parallelism)
	tokenService := security.NewJWTAccessTokenService(cfg.JWTSecret, cfg.AccessTTL)
	auditService := application.NewAuditService(repository)
	authService, err := application.NewAuthService(
		repository,
		repository,
		repository,
		repository,
		passwordHasher,
		tokenService,
		auditService,
		application.AuthServiceConfig{
			SessionIdleTTL:     cfg.SessionIdleTTL,
			SessionAbsoluteTTL: cfg.SessionAbsoluteTTL,
			LoginMaxAttempts:   cfg.LoginMaxAttempts,
			LoginWindow:        cfg.LoginWindow,
			LoginLockout:       cfg.LoginLockout,
			PasswordDenylist:   cfg.PasswordDenylist,
		},
	)
	if err != nil {
		return fmt.Errorf("create auth service: %w", err)
	}
	userService := application.NewUserService(repository)
	realtimeHub := websocketadapter.NewHub()
	realtimePublisher := application.NewPersistentRealtimePublisher(repository, realtimeHub)
	deviceService := application.NewDeviceService(repository, repository, auditService, realtimePublisher)
	chatService := application.NewChatService(repository, repository, auditService, repository, realtimePublisher)
	messageService := application.NewMessageService(repository, repository, repository, realtimePublisher)
	syncService := application.NewSyncService(repository)
	privacyService := application.NewPrivacyService(repository, auditService)

	originPolicy := origin.NewPolicy(cfg.Env, cfg.AllowedOrigins)
	apiServer := httpapi.NewServer(
		originPolicy,
		authService,
		userService,
		deviceService,
		chatService,
		messageService,
		syncService,
		privacyService,
		auditService,
		repository,
		httpapi.ServerConfig{
			CookieSecure:          cfg.CookieSecure,
			TrustProxyHeaders:     cfg.TrustProxyHeaders,
			RegistrationRateLimit: cfg.RegistrationRateLimit,
			RegistrationWindow:    cfg.RegistrationWindow,
			MaxJSONBodyBytes:      cfg.MaxJSONBodyBytes,
		},
		logger,
	)
	startRetentionWorker(ctx, repository, cfg, logger)
	websocketHandler := websocketadapter.NewHandler(authService, messageService, chatService, repository, realtimeHub, originPolicy, cfg.WSAuthTimeout, logger)
	apiServer.MountWebSocket(websocketHandler)

	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           apiServer.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serverErrors := make(chan error, 1)
	go func() {
		logger.Info("amini backend listening", slog.String("addr", cfg.HTTPAddr))
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErrors <- fmt.Errorf("http server: %w", err)
		}
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-serverErrors:
		return err
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	return nil
}

func startRetentionWorker(ctx context.Context, repository domain.RetentionRepository, cfg config.Config, logger *slog.Logger) {
	runCleanup := func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := repository.CleanupRetention(cleanupCtx, domain.RetentionConfig{MessageTTL: cfg.MessageRetention, DeviceEventTTL: cfg.DeviceEventRetention, SessionGraceTTL: cfg.SessionRetentionGrace}, time.Now().UTC()); err != nil {
			logger.Warn("retention cleanup failed", slog.Any("error", err))
		}
	}
	go runCleanup()
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runCleanup()
			}
		}
	}()
}
