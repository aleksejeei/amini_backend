package httpapi

import "net/http"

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
