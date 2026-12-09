package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"amini/internal/adapters/inbound/origin"
	"amini/internal/application"
)

type ReadinessChecker interface {
	Ping(ctx context.Context) error
}

type ServerConfig struct {
	CookieSecure          bool
	TrustProxyHeaders     bool
	RegistrationRateLimit int
	RegistrationWindow    time.Duration
	MaxJSONBodyBytes      int64
}

type Server struct {
	origins             origin.Policy
	auth                *application.AuthService
	users               *application.UserService
	devices             *application.DeviceService
	chats               *application.ChatService
	messages            *application.MessageService
	sync                *application.SyncService
	privacy             *application.PrivacyService
	audit               *application.AuditService
	readiness           ReadinessChecker
	config              ServerConfig
	registrationLimiter *slidingWindowLimiter
	logger              *slog.Logger
	mux                 *http.ServeMux
}

func NewServer(
	origins origin.Policy,
	auth *application.AuthService,
	users *application.UserService,
	devices *application.DeviceService,
	chats *application.ChatService,
	messages *application.MessageService,
	sync *application.SyncService,
	privacy *application.PrivacyService,
	audit *application.AuditService,
	readiness ReadinessChecker,
	config ServerConfig,
	logger *slog.Logger,
) *Server {
	s := &Server{
		origins:             origins,
		auth:                auth,
		users:               users,
		devices:             devices,
		audit:               audit,
		readiness:           readiness,
		config:              config,
		registrationLimiter: newSlidingWindowLimiter(),
		logger:              logger,
		mux:                 http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.requestIDMiddleware(s.securityHeadersMiddleware(s.recoverMiddleware(s.corsMiddleware(s.mux))))
}

func (s *Server) MountWebSocket(handler http.Handler) {
	s.mux.Handle("GET /ws", handler)
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /readyz", s.handleReadyz)

	s.mux.HandleFunc("POST /register", s.handleRegister)
	s.mux.HandleFunc("POST /login", s.handleLogin)
	s.mux.HandleFunc("POST /auth/refresh", s.handleRefresh)
	s.mux.HandleFunc("POST /logout", s.withAuth(s.handleLogout))
	s.mux.HandleFunc("POST /auth/change-password", s.withAuth(s.handleChangePassword))

	s.mux.HandleFunc("GET /users", s.withAuth(s.handleListUsers))
	s.mux.HandleFunc("GET /users/me", s.withAuth(s.handleGetMe))
	s.mux.HandleFunc("GET /users/{userID}/keys", s.withAuth(s.handleGetUserKeys))

	s.mux.HandleFunc("POST /devices", s.withAuth(s.handleRotateCurrentDeviceKey))
	s.mux.HandleFunc("GET /devices", s.withAuth(s.handleListDevices))
	s.mux.HandleFunc("DELETE /devices/{deviceID}", s.withAuth(s.handleRevokeDevice))

	s.mux.HandleFunc("POST /chats", s.withAuth(s.handleCreateChat))
	s.mux.HandleFunc("GET /chats", s.withAuth(s.handleListChats))
	s.mux.HandleFunc("GET /chats/{chatID}", s.withAuth(s.handleGetChat))
	s.mux.HandleFunc("POST /chats/{chatID}/messages", s.withAuth(s.handleSendMessage))
	s.mux.HandleFunc("GET /history", s.withAuth(s.handleHistory))
	s.mux.HandleFunc("POST /chats/{chatID}/members", s.withAuth(s.handleAddChatMember))
	s.mux.HandleFunc("DELETE /chats/{chatID}/members/{userID}", s.withAuth(s.handleRemoveChatMember))
	s.mux.HandleFunc("PATCH /chats/{chatID}/members/{userID}", s.withAuth(s.handleChangeChatMemberRole))
	s.mux.HandleFunc("GET /sync", s.withAuth(s.handleSync))
	s.mux.HandleFunc("GET /me/export", s.withAuth(s.handleExportMe))
	s.mux.HandleFunc("DELETE /me", s.withAuth(s.handleDeleteMe))
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.readiness.Ping(ctx); err != nil {
		s.logger.Warn("readiness check failed", "error", err, "request_id", requestIDFromContext(r.Context()))
		writeError(w, r, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "service is not ready")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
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
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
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
