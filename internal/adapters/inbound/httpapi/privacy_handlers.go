package httpapi

import (
	"net/http"

	"amini/internal/domain"
	"strconv"
)

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	since := int64(0)
	if raw := r.URL.Query().Get("since_seq"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 {
			writeValidationFailure(w, r, domain.NewValidationError("since_seq", "must be a non-negative integer"))
			return
		}
		since = parsed
	}
	limit := 200
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 500 {
			writeValidationFailure(w, r, domain.NewValidationError("limit", "must be an integer between 1 and 500"))
			return
		}
		limit = parsed
	}
	items, err := s.sync.EventsSince(r.Context(), currentAuth(r).Device.ID, since, limit)
	if err != nil {
		writeInternalError(w, r, s.logger, "list sync events", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleExportMe(w http.ResponseWriter, r *http.Request) {
	data, err := s.privacy.Export(r.Context(), currentAuth(r).User.ID, securityContext(r, s.config.TrustProxyHeaders))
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
	s.clearRefreshCookie(w)
	writeNoContent(w)
}
