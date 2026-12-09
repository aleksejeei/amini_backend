package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"amini/internal/domain"
)

func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	items, err := s.admin.Users(r.Context(), currentAuth(r))
	s.writeAdminResult(w, r, items, err, "list admin users")
}

func (s *Server) handleAdminAudit(w http.ResponseWriter, r *http.Request) {
	filter, ok := parseAuditFilter(w, r)
	if !ok {
		return
	}
	items, err := s.admin.Audit(r.Context(), currentAuth(r), filter, securityContext(r, s.config.TrustProxyHeaders))
	s.writeAdminResult(w, r, items, err, "list audit")
}

func (s *Server) handleAdminAuditVerify(w http.ResponseWriter, r *http.Request) {
	valid, lastSequence, err := s.admin.VerifyAudit(r.Context(), currentAuth(r), securityContext(r, s.config.TrustProxyHeaders))
	if err != nil {
		if errors.Is(err, domain.ErrAccessDenied) {
			writeError(w, r, http.StatusForbidden, "ACCESS_DENIED", "administrator or auditor access is required")
			return
		}
		writeInternalError(w, r, s.logger, "verify audit", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"valid": valid, "last_sequence": lastSequence})
}

func (s *Server) handleAdminUserStatus(status domain.UserStatus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := s.admin.SetStatus(r.Context(), currentAuth(r), r.PathValue("userID"), status, securityContext(r, s.config.TrustProxyHeaders))
		s.writeAdminResult(w, r, nil, err, "set user status")
	}
}

func (s *Server) handleAdminMetrics(w http.ResponseWriter, r *http.Request) {
	role := currentAuth(r).User.Role
	if role != domain.UserRoleAdmin && role != domain.UserRoleAuditor {
		writeError(w, r, http.StatusForbidden, "ACCESS_DENIED", "administrator or auditor access is required")
		return
	}
	if s.config.Metrics == nil {
		writeError(w, r, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "metrics are not enabled")
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	s.config.Metrics.WritePrometheus(w)
}

func parseAuditFilter(w http.ResponseWriter, r *http.Request) (domain.AuditFilter, bool) {
	query := r.URL.Query()
	filter := domain.AuditFilter{
		ActorUserID: query.Get("actor_user_id"), EventType: query.Get("event_type"), ObjectType: query.Get("object_type"),
		ObjectID: query.Get("object_id"), RequestID: query.Get("request_id"), Limit: 200,
	}
	if raw := query.Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 500 {
			writeValidationFailure(w, r, domain.NewValidationError("limit", "must be an integer between 1 and 500"))
			return filter, false
		}
		filter.Limit = parsed
	}
	if raw := query.Get("before_seq"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 1 {
			writeValidationFailure(w, r, domain.NewValidationError("before_seq", "must be a positive integer"))
			return filter, false
		}
		filter.BeforeSeq = parsed
	}
	if raw := query.Get("from"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeValidationFailure(w, r, domain.NewValidationError("from", "must be RFC3339 time"))
			return filter, false
		}
		filter.From = &parsed
	}
	if raw := query.Get("until"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeValidationFailure(w, r, domain.NewValidationError("until", "must be RFC3339 time"))
			return filter, false
		}
		filter.Until = &parsed
	}
	return filter, true
}

func (s *Server) writeAdminResult(w http.ResponseWriter, r *http.Request, value any, err error, op string) {
	if err != nil {
		switch {
		case writeValidationError(w, r, err):
		case errors.Is(err, domain.ErrAccessDenied):
			writeError(w, r, http.StatusForbidden, "ACCESS_DENIED", "administrator or auditor access is required")
		case errors.Is(err, domain.ErrUserNotFound):
			writeError(w, r, http.StatusNotFound, "RESOURCE_NOT_FOUND", "user was not found")
		default:
			writeInternalError(w, r, s.logger, op, err)
		}
		return
	}
	if value == nil {
		writeNoContent(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": value})
}
