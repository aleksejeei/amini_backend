package application

import (
	"context"
	"time"

	"amini/internal/domain"
)

type PrivacyService struct {
	repo  domain.PrivacyRepository
	audit *AuditService
}

func NewPrivacyService(repo domain.PrivacyRepository, audit *AuditService) *PrivacyService {
	return &PrivacyService{repo: repo, audit: audit}
}
func (s *PrivacyService) Export(ctx context.Context, userID string) (map[string]any, error) {
	return s.repo.ExportUserData(ctx, userID)
}
func (s *PrivacyService) Delete(ctx context.Context, userID string, security domain.SecurityContext) error {
	now := time.Now().UTC()
	err := s.repo.DeleteUserNow(ctx, userID, now.Add(30*24*time.Hour), now)
	if err == nil {
		actor, _ := auditActor(userID, "")
		_ = s.audit.Record(ctx, domain.AuditEventInput{ActorUserID: actor, EventType: "privacy.delete_requested", ObjectType: "user", ObjectID: userID, Result: AuditResultSuccess, SourceIP: security.IP, UserAgent: security.UserAgent, RequestID: security.RequestID})
	}
	return err
}
