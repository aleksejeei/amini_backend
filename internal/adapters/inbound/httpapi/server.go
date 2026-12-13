package httpapi

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"amini/internal/adapters/inbound/origin"
	"amini/internal/application"
	"amini/internal/domain"
	"amini/internal/infrastructure/metrics"
)

type ReadinessChecker interface {
	Ping(ctx context.Context) error
}

type ServerConfig struct {
	CookieSecure          bool
	TrustProxyHeaders     bool
	RegistrationRateLimit int
	RegistrationWindow    time.Duration
	HTTPRateLimit         int
	HTTPRateWindow        time.Duration
	MaxJSONBodyBytes      int64
	FileMaxBytes          int64
	PushEnabled           bool
	VAPIDPublicKey        string
	Metrics               *metrics.Metrics
	MetricsAllowedCIDRs   []string
}

type Server struct {
	origins              origin.Policy
	auth                 *application.AuthService
	users                *application.UserService
	devices              *application.DeviceService
	chats                *application.ChatService
	messages             *application.MessageService
	sync                 *application.SyncService
	files                *application.FileService
	push                 *application.PushService
	keyBackups           *application.KeyBackupService
	privacy              *application.PrivacyService
	admin                *application.AdminService
	audit                *application.AuditService
	readiness            ReadinessChecker
	config               ServerConfig
	registrationLimiter  *slidingWindowLimiter
	httpLimiter          *slidingWindowLimiter
	securityAuditLimiter *slidingWindowLimiter
	logger               *slog.Logger
	mux                  *http.ServeMux
}

func NewServer(
	origins origin.Policy,
	auth *application.AuthService,
	users *application.UserService,
	devices *application.DeviceService,
	chats *application.ChatService,
	messages *application.MessageService,
	sync *application.SyncService,
	files *application.FileService,
	push *application.PushService,
	keyBackups *application.KeyBackupService,
	privacy *application.PrivacyService,
	admin *application.AdminService,
	audit *application.AuditService,
	readiness ReadinessChecker,
	config ServerConfig,
	logger *slog.Logger,
) *Server {
	s := &Server{
		origins:              origins,
		auth:                 auth,
		users:                users,
		devices:              devices,
		chats:                chats,
		messages:             messages,
		sync:                 sync,
		files:                files,
		push:                 push,
		keyBackups:           keyBackups,
		privacy:              privacy,
		admin:                admin,
		audit:                audit,
		readiness:            readiness,
		config:               config,
		registrationLimiter:  newSlidingWindowLimiter(),
		httpLimiter:          newSlidingWindowLimiter(),
		securityAuditLimiter: newSlidingWindowLimiter(),
		logger:               logger,
		mux:                  http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.requestIDMiddleware(s.metricsMiddleware(s.securityHeadersMiddleware(s.recoverMiddleware(s.corsMiddleware(s.rateLimitMiddleware(s.mux))))))
}

func (s *Server) MountWebSocket(handler http.Handler) {
	s.mux.Handle("GET /ws", handler)
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /readyz", s.handleReadyz)
	s.mux.HandleFunc("GET /metrics", s.handleMetrics)

	s.mux.HandleFunc("POST /register", s.handleRegister)
	s.mux.HandleFunc("POST /login", s.handleLogin)
	s.mux.HandleFunc("POST /auth/refresh", s.handleRefresh)
	s.mux.HandleFunc("POST /logout", s.withAuth(s.handleLogout))
	s.mux.HandleFunc("POST /auth/change-password", s.withAuth(s.handleChangePassword))

	s.mux.HandleFunc("GET /users", s.withAuth(s.handleListUsers))
	s.mux.HandleFunc("GET /users/{userID}/keys", s.withAuth(s.handleGetUserKeys))

	s.mux.HandleFunc("POST /devices", s.withAuth(s.handleRegisterDeviceKey))
	s.mux.HandleFunc("GET /devices", s.withAuth(s.handleListDevices))
	s.mux.HandleFunc("PATCH /devices/{deviceID}", s.withAuth(s.handleRenameDevice))
	s.mux.HandleFunc("DELETE /devices/{deviceID}", s.withAuth(s.handleRevokeDevice))

	s.mux.HandleFunc("POST /groups", s.withAuth(s.handleCreateGroup))
	s.mux.HandleFunc("GET /groups", s.withAuth(s.handleListGroups))
	s.mux.HandleFunc("GET /groups/{chatID}", s.withAuth(s.handleGetGroup))
	s.mux.HandleFunc("POST /groups/{chatID}/members", s.withAuth(s.handleAddGroupMember))
	s.mux.HandleFunc("DELETE /groups/{chatID}/members/{userID}", s.withAuth(s.handleRemoveGroupMember))
	s.mux.HandleFunc("PATCH /groups/{chatID}/members/{userID}", s.withAuth(s.handleChangeGroupMemberRole))
	s.mux.HandleFunc("GET /chats", s.withAuth(s.handleListChats))
	s.mux.HandleFunc("GET /chats/{chatID}", s.withAuth(s.handleGetChat))
	s.mux.HandleFunc("PATCH /chats/{chatID}/notifications", s.withAuth(s.handleSetChatNotifications))
	s.mux.HandleFunc("GET /history", s.withAuth(s.handleHistory))
	s.mux.HandleFunc("GET /history/recovery", s.withAuth(s.handleRecoveryPage))
	s.mux.HandleFunc("POST /history/recovery", s.withAuth(s.handleRestoreKeys))
	s.mux.HandleFunc("GET /sync", s.withAuth(s.handleSync))
	s.mux.HandleFunc("POST /files", s.withAuth(s.handleUploadFile))
	s.mux.HandleFunc("GET /files/{fileID}", s.withAuth(s.handleDownloadFile))
	s.mux.HandleFunc("GET /push/config", s.withAuth(s.handlePushConfig))
	s.mux.HandleFunc("POST /push/subscribe", s.withAuth(s.handlePushSubscribe))
	s.mux.HandleFunc("DELETE /push/subscribe", s.withAuth(s.handlePushUnsubscribe))
	s.mux.HandleFunc("GET /me/key-backups", s.withAuth(s.handleListKeyBackups))
	s.mux.HandleFunc("PUT /devices/{deviceID}/key-backup", s.withAuth(s.handleUpsertKeyBackup))
	s.mux.HandleFunc("DELETE /devices/{deviceID}/key-backup", s.withAuth(s.handleDeleteKeyBackup))
	s.mux.HandleFunc("GET /me/export", s.withAuth(s.handleExportMe))
	s.mux.HandleFunc("DELETE /me", s.withAuth(s.handleDeleteMe))
	s.mux.HandleFunc("GET /admin/users", s.withAuth(s.handleAdminUsers))
	s.mux.HandleFunc("POST /admin/users/{userID}/block", s.withAuth(s.handleAdminUserStatus(domain.UserStatusBlocked)))
	s.mux.HandleFunc("POST /admin/users/{userID}/unblock", s.withAuth(s.handleAdminUserStatus(domain.UserStatusActive)))
	s.mux.HandleFunc("POST /admin/users/{userID}/delete", s.withAuth(s.handleAdminUserStatus(domain.UserStatusDeleted)))
	s.mux.HandleFunc("GET /audit", s.withAuth(s.handleAdminAudit))
	s.mux.HandleFunc("GET /audit/verify", s.withAuth(s.handleAdminAuditVerify))
	s.mux.HandleFunc("GET /admin/metrics", s.withAuth(s.handleAdminMetrics))
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	err := s.readiness.Ping(ctx)
	if s.config.Metrics != nil {
		s.config.Metrics.SetDatabaseAvailable(err == nil)
	}
	if err != nil {
		s.logger.Warn("readiness check failed", "error", err, "request_id", requestIDFromContext(r.Context()))
		writeError(w, r, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "service is not ready")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if s.config.Metrics == nil || !metricsIPAllowed(clientIP(r, s.config.TrustProxyHeaders), s.config.MetricsAllowedCIDRs) {
		writeError(w, r, http.StatusForbidden, "ACCESS_DENIED", "metrics are available only from internal networks")
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	s.config.Metrics.WritePrometheus(w)
}

func metricsIPAllowed(rawIP string, allowedCIDRs []string) bool {
	ip := parseIP(rawIP)
	if ip == nil {
		return false
	}
	for _, cidr := range allowedCIDRs {
		_, network, err := net.ParseCIDR(cidr)
		if err == nil && network.Contains(ip) {
			return true
		}
	}
	return false
}

func parseIP(value string) net.IP {
	if parsed := net.ParseIP(strings.TrimSpace(value)); parsed != nil {
		return parsed
	}
	if host, _, err := net.SplitHostPort(value); err == nil {
		return net.ParseIP(host)
	}
	return nil
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originHeader := r.Header.Get("Origin")
		originAllowed := originHeader != "" && s.origins.Allows(originHeader)
		if originHeader != "" && !originAllowed && r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, r, http.StatusForbidden, "ACCESS_DENIED", "origin is not allowed")
			return
		}
		if originAllowed {
			w.Header().Set("Access-Control-Allow-Origin", s.origins.HeaderValue(originHeader))
			w.Header().Add("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Request-Id")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			if originHeader != "" && !originAllowed {
				writeError(w, r, http.StatusForbidden, "ACCESS_DENIED", "origin is not allowed")
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
