package application

import (
	"context"
	"errors"
	"testing"

	"amini/internal/domain"
)

func TestChangeMembershipRejectsMalformedTargetUserID(t *testing.T) {
	service := NewChatService(nil, nil, nil, nil, nil, nil, nil)
	actor := domain.AuthContext{
		User:   domain.User{ID: "11111111-1111-4111-8111-111111111111", Status: domain.UserStatusActive},
		Device: domain.Device{ID: "22222222-2222-4222-8222-222222222222"},
	}
	for _, action := range []string{"add", "remove", "role"} {
		err := service.ChangeMembership(context.Background(), actor, "ffffffff-ffff-4fff-8fff-ffffffffffff", "not-a-uuid", action, domain.ChatMemberRoleMember, domain.SecurityContext{})
		var validationErr *domain.ValidationError
		if !errors.As(err, &validationErr) {
			t.Fatalf("action %s: err=%v, want ValidationError for malformed user_id (must fail before reaching PostgreSQL)", action, err)
		}
		found := false
		for _, violation := range validationErr.Violations {
			found = found || violation.Field == "user_id"
		}
		if !found {
			t.Fatalf("action %s: violations=%#v, want user_id violation", action, validationErr.Violations)
		}
	}
}
