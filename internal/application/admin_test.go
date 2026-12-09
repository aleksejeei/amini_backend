package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"amini/internal/domain"
)

type adminFakeRepository struct {
	users        []domain.AdminUser
	auditEntries []domain.AuditLogEntry
	statusCalls  []domain.UserStatus
	privacyCalls int
}

func (r *adminFakeRepository) ListUsersAdmin(context.Context, int) ([]domain.AdminUser, error) {
	return r.users, nil
}
func (r *adminFakeRepository) SetUserStatus(_ context.Context, _ string, status domain.UserStatus, _ time.Time) error {
	r.statusCalls = append(r.statusCalls, status)
	return nil
}
func (r *adminFakeRepository) PromoteBootstrapAdmin(context.Context, string) (bool, error) {
	return false, nil
}
func (r *adminFakeRepository) ListAuditEvents(context.Context, domain.AuditFilter) ([]domain.AuditLogEntry, error) {
	return r.auditEntries, nil
}
func (r *adminFakeRepository) VerifyAuditChain(context.Context) (bool, int64, error) {
	return true, 1, nil
}
func (r *adminFakeRepository) ExportUserData(context.Context, string) (map[string]any, error) {
	return nil, nil
}
func (r *adminFakeRepository) DeleteUserNow(context.Context, string, time.Time, time.Time) error {
	r.privacyCalls++
	return nil
}

func adminActor(role domain.UserRole) domain.AuthContext {
	return domain.AuthContext{
		User:   domain.User{ID: "11111111-1111-1111-1111-111111111111", Role: role, Status: domain.UserStatusActive},
		Device: domain.Device{ID: "22222222-2222-2222-2222-222222222222"},
	}
}

func TestAdminServicePermissions(t *testing.T) {
	repo := &adminFakeRepository{}
	audit := NewAuditService(repoAuditRecorder{})
	service := NewAdminService(repo, repo, audit, nil)
	ctx := context.Background()

	if _, err := service.Users(ctx, adminActor(domain.UserRoleUser)); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("ordinary user must not list admin users: %v", err)
	}
	if _, err := service.Audit(ctx, adminActor(domain.UserRoleUser), domain.AuditFilter{}, domain.SecurityContext{}); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("ordinary user must not read audit: %v", err)
	}
	if _, err := service.Audit(ctx, adminActor(domain.UserRoleAuditor), domain.AuditFilter{}, domain.SecurityContext{}); err != nil {
		t.Fatalf("auditor must read audit: %v", err)
	}
	if err := service.SetStatus(ctx, adminActor(domain.UserRoleAuditor), "33333333-3333-3333-3333-333333333333", domain.UserStatusBlocked, domain.SecurityContext{}); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("auditor must not change users: %v", err)
	}
	if err := service.SetStatus(ctx, adminActor(domain.UserRoleAdmin), "33333333-3333-3333-3333-333333333333", domain.UserStatusBlocked, domain.SecurityContext{}); err != nil {
		t.Fatalf("admin must block users: %v", err)
	}
}

func TestAdminDeleteUsesPrivacyDeletionAndSelfLockoutRejected(t *testing.T) {
	repo := &adminFakeRepository{}
	service := NewAdminService(repo, repo, NewAuditService(repoAuditRecorder{}), nil)
	actor := adminActor(domain.UserRoleAdmin)
	target := "33333333-3333-3333-3333-333333333333"
	if err := service.SetStatus(context.Background(), actor, target, domain.UserStatusDeleted, domain.SecurityContext{}); err != nil {
		t.Fatalf("admin delete failed: %v", err)
	}
	if repo.privacyCalls != 1 {
		t.Fatalf("admin deletion must use privacy deletion workflow, calls=%d", repo.privacyCalls)
	}
	if err := service.SetStatus(context.Background(), actor, actor.User.ID, domain.UserStatusBlocked, domain.SecurityContext{}); err == nil {
		t.Fatal("admin self-block was accepted")
	}
}

type repoAuditRecorder struct{}

func (repoAuditRecorder) AppendAuditEvent(context.Context, domain.AuditEventInput) error { return nil }
