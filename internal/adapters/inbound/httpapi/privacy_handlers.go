package httpapi

import (
	"net/http"
	"strconv"
)

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	since := int64(0)
	if raw := r.URL.Query().Get("since_seq"); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed >= 0 {
			since = parsed
		}
	}
	limit := 200
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 500 {
			limit = parsed
		}
	}
	items, err := s.sync.EventsSince(r.Context(), currentAuth(r).Device.ID, since, limit)
	if err != nil {
		writeInternalError(w, r, s.logger, "list sync events", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleExportMe(w http.ResponseWriter, r *http.Request) {
	data, err := s.privacy.Export(r.Context(), currentAuth(r).User.ID)
	if err != nil {
		writeInternalError(w, r, s.logger, "export user data", err)
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) handleDeleteMe(w http.ResponseWriter, r *http.Request) {
	auth := currentAuth(r)
	if err := s.privacy.Delete(r.Context(), auth.User.ID, securityContext(r, s.config.TrustProxyHeaders)); err != nil {
		writeInternalError(w, r, s.logger, "delete user", err)
		return
	}
	writeNoContent(w)
}
