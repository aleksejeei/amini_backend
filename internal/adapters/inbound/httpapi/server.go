package httpapi

import (
	"log/slog"
	"net/http"

	"amini/internal/adapters/inbound/origin"
	"amini/internal/application"
	"amini/internal/domain"
)

type Server struct {
	origins          origin.Policy
	auth             *application.AuthService
	users            *application.UserService
	chats            *application.ChatService
	messages         *application.MessageService
	presence         domain.PresenceProvider
	websocketHandler http.Handler
	logger           *slog.Logger
	mux              *http.ServeMux
}

func NewServer(
	origins origin.Policy,
	auth *application.AuthService,
	users *application.UserService,
	chats *application.ChatService,
	messages *application.MessageService,
	presence domain.PresenceProvider,
	websocketHandler http.Handler,
	logger *slog.Logger,
) *Server {
	s := &Server{
		origins:          origins,
		auth:             auth,
		users:            users,
		chats:            chats,
		messages:         messages,
		presence:         presence,
		websocketHandler: websocketHandler,
		logger:           logger,
		mux:              http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.recoverMiddleware(s.corsMiddleware(s.mux))
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /health", s.handleHealth)

	s.mux.HandleFunc("POST /register", s.handleRegister)
	s.mux.HandleFunc("POST /login", s.handleLogin)

	s.mux.HandleFunc("GET /users", s.withAuth(s.handleListUsers))
	s.mux.HandleFunc("GET /users/me", s.withAuth(s.handleGetMe))
	s.mux.HandleFunc("PUT /users/me/public-key", s.withAuth(s.handleSetPublicKey))
	s.mux.HandleFunc("GET /users/{userID}/public-key", s.withAuth(s.handleGetPublicKey))

	s.mux.HandleFunc("POST /chats/direct", s.withAuth(s.handleCreateDirectChat))
	s.mux.HandleFunc("POST /chats/group", s.withAuth(s.handleCreateGroupChat))
	s.mux.HandleFunc("GET /chats", s.withAuth(s.handleListChats))
	s.mux.HandleFunc("GET /chats/{chatID}", s.withAuth(s.handleGetChat))
	s.mux.HandleFunc("GET /chats/{chatID}/messages", s.withAuth(s.handleListMessages))
	s.mux.HandleFunc("GET /chats/{chatID}/sync", s.withAuth(s.handleSyncChat))
	s.mux.HandleFunc("GET /history", s.withAuth(s.handleHistory))

	s.mux.Handle("GET /ws", s.websocketHandler)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originHeader := r.Header.Get("Origin")
		if originHeader != "" && s.origins.Allows(originHeader) {
			w.Header().Set("Access-Control-Allow-Origin", s.origins.HeaderValue(originHeader))
			w.Header().Add("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				s.logger.Error("panic while handling request", slog.String("method", r.Method), slog.String("path", r.URL.Path), slog.Any("panic", recovered))
				writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
