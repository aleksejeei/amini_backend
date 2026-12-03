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
	"amini/internal/adapters/inbound/websocket"
	"amini/internal/adapters/outbound/postgresstore"
	"amini/internal/adapters/outbound/security"
	"amini/internal/application"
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
	passwordHasher := security.NewBcryptPasswordHasher()
	tokenService := security.NewJWTTokenService(cfg.JWTSecret, cfg.JWTTTL)
	realtimeHub := websocket.NewHub()

	authService := application.NewAuthService(repository, passwordHasher, tokenService)
	userService := application.NewUserService(repository, realtimeHub)
	chatService := application.NewChatService(repository, repository, realtimeHub)
	messageService := application.NewMessageService(repository, repository, realtimeHub, realtimeHub, logger)

	originPolicy := origin.NewPolicy(cfg.Env, cfg.AllowedOrigins)
	websocketHandler := websocket.NewHandler(
		originPolicy,
		cfg.WSMaxMessageBytes,
		authService,
		userService,
		messageService,
		realtimeHub,
		logger,
	)
	defer websocketHandler.Close()

	apiServer := httpapi.NewServer(
		originPolicy,
		authService,
		userService,
		chatService,
		messageService,
		realtimeHub,
		websocketHandler,
		logger,
	)

	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           apiServer.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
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
		websocketHandler.Close()
		return err
	}

	websocketHandler.Close()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	return nil
}
