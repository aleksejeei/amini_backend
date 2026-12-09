package application

import (
	"context"
	"time"

	"amini/internal/domain"
)

const (
	AuditResultSuccess = "success"
	AuditResultFailure = "failure"
)

type AuditService struct {
	repository domain.AuditRepository
}

func NewAuditService(repository domain.AuditRepository) *AuditService {
	return &AuditService{repository: repository}
}

func (s *AuditService) Record(ctx context.Context, input domain.AuditEventInput) error {
	if input.OccurredAt.IsZero() {
		input.OccurredAt = time.Now().UTC()
	}
	if input.Result == "" {
		input.Result = AuditResultSuccess
	}
	if input.Metadata == nil {
		input.Metadata = map[string]any{}
	}
	return s.repository.AppendAuditEvent(ctx, input)
}

func auditActor(userID, deviceID string) (*string, *string) {
	var actorUserID, actorDeviceID *string
	if userID != "" {
		actorUserID = &userID
	}
	if deviceID != "" {
		actorDeviceID = &deviceID
	}
	return actorUserID, actorDeviceID
}
