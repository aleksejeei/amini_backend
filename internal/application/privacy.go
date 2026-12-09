package application

import (
	"context"
	"time"

	"amini/internal/domain"
)

type PrivacyService struct {
	repo      domain.PrivacyRepository
	audit     *AuditService
	publisher domain.RealtimePublisher
}

func NewPrivacyService(repo domain.PrivacyRepository, audit *AuditService, publisher ...domain.RealtimePublisher) *PrivacyService {
	service := &PrivacyService{repo: repo, audit: audit}
	if len(publisher) > 0 {
		service.publisher = publisher[0]
	}
	return service
}
func (s *PrivacyService) Export(ctx context.Context, userID string, security domain.SecurityContext) (map[string]any, error) {
	data, err := s.repo.ExportUserData(ctx, userID)
	if err == nil {
		actor, _ := auditActor(userID, "")
		_ = s.audit.Record(ctx, domain.AuditEventInput{ActorUserID: actor, EventType: "privacy.export_requested", ObjectType: "user", ObjectID: userID, Result: AuditResultSuccess, SourceIP: security.IP, UserAgent: security.UserAgent, RequestID: security.RequestID})
	}
	return data, err
}
func (s *PrivacyService) Delete(ctx context.Context, userID string, security domain.SecurityContext) error {
	now := time.Now().UTC()
	err := s.repo.DeleteUserNow(ctx, userID, now.Add(30*24*time.Hour), now)
	if err == nil {
		if s.publisher != nil {
			s.publisher.DisconnectUser(userID, "account deleted")
		}
		actor, _ := auditActor(userID, "")
		_ = s.audit.Record(ctx, domain.AuditEventInput{ActorUserID: actor, EventType: "privacy.delete_requested", ObjectType: "user", ObjectID: userID, Result: AuditResultSuccess, SourceIP: security.IP, UserAgent: security.UserAgent, RequestID: security.RequestID})
	}
	return err
}
