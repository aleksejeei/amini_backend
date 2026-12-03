package api

import (
	"log"
	"net/http"
	"strings"

	"amini/internal/auth"
	"amini/internal/config"
	"amini/internal/store"
)

type Server struct {
	cfg    config.Config
	store  store.Store
	tokens *auth.TokenService
	hub    *Hub
	mux    *http.ServeMux
}

func NewServer(cfg config.Config, store store.Store, tokens *auth.TokenService) *Server {
	s := &Server{
		cfg:    cfg,
		store:  store,
		tokens: tokens,
		hub:    NewHub(),
		mux:    http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.recoverMiddleware(s.corsMiddleware(s.mux))
}

func (s *Server) Close() {
	s.hub.CloseAll()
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

	s.mux.HandleFunc("GET /ws", s.handleWebSocket)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) writeInternalError(w http.ResponseWriter, operation string, err error) {
	log.Printf("%s: %v", operation, err)
	writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && s.isOriginAllowed(origin) {
			allowedOrigin := origin
			for _, configured := range s.cfg.WSAllowedOrigins {
				if configured == "*" {
					allowedOrigin = "*"
					break
				}
			}
			if len(s.cfg.WSAllowedOrigins) == 0 && !strings.EqualFold(s.cfg.Env, "production") {
				allowedOrigin = origin
			}
			w.Header().Set("Access-Control-Allow-Origin", allowedOrigin)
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

func (s *Server) isOriginAllowed(origin string) bool {
	if len(s.cfg.WSAllowedOrigins) == 0 {
		return !strings.EqualFold(s.cfg.Env, "production")
	}
	for _, allowed := range s.cfg.WSAllowedOrigins {
		if allowed == "*" || strings.EqualFold(allowed, origin) {
			return true
		}
	}
	return false
}

func (s *Server) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("panic while handling %s %s: %v", r.Method, r.URL.Path, recovered)
				writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
