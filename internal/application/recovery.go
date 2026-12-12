package application

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"

	"amini/internal/domain"

	"github.com/google/uuid"
)

const RecoveryPageSize = 100

func recoveryScope(auth domain.AuthContext, source string) (domain.RecoveryScope, error) {
	id, err := uuid.Parse(source)
	if err != nil || id.String() != source || source == auth.Device.ID {
		return domain.RecoveryScope{}, domain.NewValidationError("source_device_id", "must identify a different device by canonical UUID")
	}
	if !auth.Device.Active() || !auth.Device.HasKey() {
		return domain.RecoveryScope{}, domain.ErrKeyMismatch
	}
	return domain.RecoveryScope{
		UserID: auth.User.ID, SourceDeviceID: source,
		TargetDeviceID: auth.Device.ID, TargetFingerprint: auth.Device.Fingerprint,
	}, nil
}

func (s *KeyBackupService) RecoveryPage(ctx context.Context, auth domain.AuthContext, source string, after int64, limit int) ([]domain.RecoveryMessage, error) {
	scope, err := recoveryScope(auth, source)
	if err != nil {
		return nil, err
	}
	if after < 0 {
		return nil, domain.NewValidationError("after_seq", "must be non-negative")
	}
	if limit < 1 || limit > RecoveryPageSize {
		return nil, domain.NewValidationError("limit", "must be between 1 and 100")
	}
	return s.backups.ListRecoveryMessages(ctx, scope, after, limit+1)
}

func (s *KeyBackupService) RestoreKeys(ctx context.Context, auth domain.AuthContext, source, fingerprint string, keys []domain.RestoredKey) error {
	scope, err := recoveryScope(auth, source)
	if err != nil {
		return err
	}
	if fingerprint != scope.TargetFingerprint {
		return domain.ErrKeyMismatch
	}
	if len(keys) == 0 || len(keys) > RecoveryPageSize {
		return domain.NewValidationError("keys", "must contain 1 to 100 envelopes")
	}
	der, err := base64.StdEncoding.DecodeString(auth.Device.PublicKey)
	if err != nil {
		return domain.ErrKeyMismatch
	}
	pub, err := x509.ParsePKIXPublicKey(der)
	rsaKey, ok := pub.(*rsa.PublicKey)
	if err != nil || !ok {
		return domain.ErrKeyMismatch
	}
	seen := make(map[string]bool, len(keys))
	for _, k := range keys {
		id, err := uuid.Parse(k.MessageID)
		if err != nil || id.String() != k.MessageID || seen[k.MessageID] {
			return domain.NewValidationError("keys.message_id", "must be a unique canonical UUID")
		}
		seen[k.MessageID] = true
		raw, err := base64.StdEncoding.DecodeString(k.Key)
		if err != nil || len(raw) != rsaKey.Size() || base64.StdEncoding.EncodeToString(raw) != k.Key {
			return domain.NewValidationError("keys.key", "must be canonical Base64 of a target RSA envelope")
		}
	}
	return s.backups.RestoreMessageKeys(ctx, scope, keys)
}
