package application

import (
	"context"
	"time"

	"amini/internal/domain"
)

type AdminService struct {
	repo      domain.AdminRepository
	privacy   domain.PrivacyRepository
	audit     *AuditService
	publisher domain.RealtimePublisher
}

func NewAdminService(repo domain.AdminRepository, privacy domain.PrivacyRepository, audit *AuditService, publisher domain.RealtimePublisher) *AdminService {
	return &AdminService{repo: repo, privacy: privacy, audit: audit, publisher: publisher}
}

func requireAdmin(user domain.User) error {
	if user.Role != domain.UserRoleAdmin {
		return domain.ErrAccessDenied
	}
	return nil
}

func requireAuditReader(user domain.User) error {
	if user.Role != domain.UserRoleAdmin && user.Role != domain.UserRoleAuditor {
		return domain.ErrAccessDenied
	}
	return nil
}

func (s *AdminService) Users(ctx context.Context, actor domain.AuthContext) ([]domain.AdminUser, error) {
	if err := requireAdmin(actor.User); err != nil {
		return nil, err
	}
	return s.repo.ListUsersAdmin(ctx, 200)
}

func (s *AdminService) SetStatus(ctx context.Context, actor domain.AuthContext, userID string, status domain.UserStatus, securityContext domain.SecurityContext) error {
	if err := requireAdmin(actor.User); err != nil {
		return err
	}
	if err := validateUUID(userID, "user_id"); err != nil {
		return err
	}
	if status != domain.UserStatusActive && status != domain.UserStatusBlocked && status != domain.UserStatusDeleted {
		return domain.NewValidationError("status", "is unsupported")
	}
	if userID == actor.User.ID && status != domain.UserStatusActive {
		return domain.NewValidationError("user_id", "administrator cannot block or delete themselves")
	}

	var err error
	if status == domain.UserStatusDeleted {
		now := time.Now().UTC()
		err = s.privacy.DeleteUserNow(ctx, userID, now.Add(30*24*time.Hour), now)
	} else {
		err = s.repo.SetUserStatus(ctx, userID, status, time.Now().UTC())
	}
	if err != nil {
		s.recordAdminAudit(ctx, actor, securityContext, "admin.user_status_changed", userID, AuditResultFailure, map[string]any{"status": status})
		return err
	}
	if status != domain.UserStatusActive && s.publisher != nil {
		s.publisher.DisconnectUser(userID, "user status changed")
	}
	s.recordAdminAudit(ctx, actor, securityContext, "admin.user_status_changed", userID, AuditResultSuccess, map[string]any{"status": status})
	return nil
}

func (s *AdminService) Audit(ctx context.Context, actor domain.AuthContext, filter domain.AuditFilter, securityContext domain.SecurityContext) ([]domain.AuditLogEntry, error) {
	if err := requireAuditReader(actor.User); err != nil {
		return nil, err
	}
	items, err := s.repo.ListAuditEvents(ctx, filter)
	if err != nil {
		return nil, err
	}
	s.recordAdminAudit(ctx, actor, securityContext, "audit.read", "audit_log", AuditResultSuccess, map[string]any{"count": len(items)})
	return items, nil
}

func (s *AdminService) VerifyAudit(ctx context.Context, actor domain.AuthContext, securityContext domain.SecurityContext) (bool, int64, error) {
	if err := requireAuditReader(actor.User); err != nil {
		return false, 0, err
	}
	valid, lastSequence, err := s.repo.VerifyAuditChain(ctx)
	if err != nil {
		return false, 0, err
	}
	s.recordAdminAudit(ctx, actor, securityContext, "audit.verified", "audit_log", AuditResultSuccess, map[string]any{"valid": valid, "last_sequence": lastSequence})
	return valid, lastSequence, nil
}

func (s *AdminService) recordAdminAudit(ctx context.Context, actor domain.AuthContext, securityContext domain.SecurityContext, eventType, objectID, result string, metadata map[string]any) {
	actorUserID, actorDeviceID := auditActor(actor.User.ID, actor.Device.ID)
	_ = s.audit.Record(ctx, domain.AuditEventInput{
		ActorUserID: actorUserID, ActorDeviceID: actorDeviceID,
		EventType: eventType, ObjectType: "admin", ObjectID: objectID, Result: result,
		SourceIP: securityContext.IP, UserAgent: securityContext.UserAgent, RequestID: securityContext.RequestID, Metadata: metadata,
	})
}
