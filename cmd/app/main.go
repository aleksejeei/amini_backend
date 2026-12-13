package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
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
	"amini/internal/adapters/outbound/filestorage"
	"amini/internal/adapters/outbound/postgresstore"
	"amini/internal/adapters/outbound/security"
	"amini/internal/adapters/outbound/webpush"
	"amini/internal/application"
	"amini/internal/domain"
	"amini/internal/infrastructure/config"
	"amini/internal/infrastructure/logging"
	"amini/internal/infrastructure/metrics"
	"amini/internal/infrastructure/postgres"
)

func main() {
	logger := logging.New()
	if len(os.Args) > 1 && os.Args[1] == "audit-event" {
		if err := runAuditEventCLI(context.Background(), os.Args[2:], logger); err != nil {
			logger.Error("audit event command failed", slog.Any("error", err))
			os.Exit(1)
		}
		return
	}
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
			RefreshTTL:         cfg.RefreshTTL,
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

	if cfg.AdminBootstrapUsername != "" {
		promoted, err := repository.PromoteBootstrapAdmin(ctx, cfg.AdminBootstrapUsername)
		if err != nil {
			return fmt.Errorf("bootstrap administrator: %w", err)
		}
		if promoted {
			_ = auditService.Record(ctx, domain.AuditEventInput{EventType: "admin.bootstrap_promoted", ObjectType: "user", ObjectID: cfg.AdminBootstrapUsername, Result: application.AuditResultSuccess, Metadata: map[string]any{"source": "ADMIN_BOOTSTRAP_USERNAME"}})
			logger.Warn("bootstrap administrator promoted; unset ADMIN_BOOTSTRAP_USERNAME after initial setup")
		}
	}

	userService := application.NewUserService(repository)
	metricsRegistry := metrics.New()
	realtimeHub := websocketadapter.NewHub(metricsRegistry)
	realtimePublisher := realtimeHub
	authService.SetRealtimePublisher(realtimePublisher)
	syncEventService := application.NewSyncEventService(repository, realtimePublisher)
	deviceService := application.NewDeviceService(repository, repository, auditService, syncEventService, realtimePublisher)
	chatService := application.NewChatService(repository, repository, repository, auditService, repository, syncEventService, realtimePublisher)

	fileStorage, err := filestorage.NewLocalStorage(cfg.FileStorageDir)
	if err != nil {
		return fmt.Errorf("create file storage: %w", err)
	}
	fileService := application.NewFileService(repository, fileStorage, repository, cfg.FileMaxBytes, cfg.FileAllowedTypes)

	var pushSender domain.PushSender
	if cfg.PushEnabled {
		pushSender, err = webpush.NewSender(cfg.VAPIDPublicKey, cfg.VAPIDPrivateKey, cfg.VAPIDSubject)
		if err != nil {
			return fmt.Errorf("configure web push: %w", err)
		}
	}
	pushService := application.NewPushService(repository, pushSender)
	pushService.Start(ctx, 2)
	messageService := application.NewMessageService(repository, repository, repository, syncEventService, realtimePublisher, pushService)
	keyBackupService := application.NewKeyBackupService(repository, repository, cfg.KeyBackupMaxBytes)
	syncService := application.NewSyncService(repository)
	privacyService := application.NewPrivacyService(repository, auditService, realtimePublisher)
	adminService := application.NewAdminService(repository, repository, auditService, realtimePublisher)

	originPolicy := origin.NewPolicy(cfg.Env, cfg.AllowedOrigins)
	apiServer := httpapi.NewServer(
		originPolicy,
		authService,
		userService,
		deviceService,
		chatService,
		messageService,
		syncService,
		fileService,
		pushService,
		keyBackupService,
		privacyService,
		adminService,
		auditService,
		repository,
		httpapi.ServerConfig{
			CookieSecure:          cfg.CookieSecure,
			TrustProxyHeaders:     cfg.TrustProxyHeaders,
			RegistrationRateLimit: cfg.RegistrationRateLimit,
			RegistrationWindow:    cfg.RegistrationWindow,
			HTTPRateLimit:         cfg.HTTPRateLimit,
			HTTPRateWindow:        cfg.HTTPRateWindow,
			MaxJSONBodyBytes:      cfg.MaxJSONBodyBytes,
			FileMaxBytes:          cfg.FileMaxBytes,
			PushEnabled:           cfg.PushEnabled,
			VAPIDPublicKey:        cfg.VAPIDPublicKey,
			Metrics:               metricsRegistry,
			MetricsAllowedCIDRs:   cfg.MetricsAllowedCIDRs,
		},
		logger,
	)
	startRetentionWorker(ctx, repository, fileService, cfg, logger)
	websocketHandler := websocketadapter.NewHandler(authService, messageService, chatService, deviceService, repository, realtimeHub, originPolicy, cfg.WSAuthTimeout, logger)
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

func runAuditEventCLI(ctx context.Context, args []string, logger *slog.Logger) error {
	flags := flag.NewFlagSet("audit-event", flag.ContinueOnError)
	eventType := flags.String("type", "", "audit event type")
	objectType := flags.String("object-type", "operations", "audit object type")
	objectID := flags.String("object-id", "", "audit object id")
	result := flags.String("result", application.AuditResultSuccess, "success or failure")
	metadataJSON := flags.String("metadata-json", "{}", "small JSON object with non-secret metadata")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *eventType == "" || len(*eventType) > 128 {
		return errors.New("audit event type is required and must be at most 128 characters")
	}
	if *result != application.AuditResultSuccess && *result != application.AuditResultFailure {
		return errors.New("audit result must be success or failure")
	}
	if len(*metadataJSON) > 4096 {
		return errors.New("metadata-json is too large")
	}
	metadata := map[string]any{}
	if err := json.Unmarshal([]byte(*metadataJSON), &metadata); err != nil {
		return fmt.Errorf("metadata-json must be an object: %w", err)
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	pool, err := postgres.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	defer pool.Close()
	repository := postgresstore.New(pool)
	auditService := application.NewAuditService(repository)
	if err := auditService.Record(ctx, domain.AuditEventInput{EventType: *eventType, ObjectType: *objectType, ObjectID: *objectID, Result: *result, Metadata: metadata}); err != nil {
		return err
	}
	logger.Info("audit event recorded", slog.String("event_type", *eventType), slog.String("object_type", *objectType))
	return nil
}

func startRetentionWorker(ctx context.Context, repository domain.RetentionRepository, files *application.FileService, cfg config.Config, logger *slog.Logger) {
	runCleanup := func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		now := time.Now().UTC()
		if err := repository.CleanupRetention(cleanupCtx, domain.RetentionConfig{MessageTTL: cfg.MessageRetention, DeviceEventTTL: cfg.DeviceEventRetention, SessionGraceTTL: cfg.SessionRetentionGrace, FileTTL: cfg.FileRetention}, now); err != nil {
			logger.Warn("retention cleanup failed", slog.Any("error", err))
		}
		if err := files.CleanupExpired(cleanupCtx, now.Add(-cfg.FileRetention), 200); err != nil {
			logger.Warn("file retention cleanup failed", slog.Any("error", err))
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
