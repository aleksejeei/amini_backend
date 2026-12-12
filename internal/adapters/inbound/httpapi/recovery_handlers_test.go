package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"amini/internal/application"
	"amini/internal/domain"

	"github.com/google/uuid"
)

type recoveryStore struct {
	domain.KeyBackupRepository
	scope domain.RecoveryScope
	keys  []domain.RestoredKey
}

func (s *recoveryStore) RestoreMessageKeys(_ context.Context, scope domain.RecoveryScope, keys []domain.RestoredKey) error {
	s.scope, s.keys = scope, keys
	return nil
}

func TestRestoreKeysBindsEnvelopesToCurrentDevice(t *testing.T) {
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	auth := domain.AuthContext{
		User:   domain.User{ID: uuid.NewString()},
		Device: domain.Device{ID: uuid.NewString(), PublicKey: base64.StdEncoding.EncodeToString(der), Fingerprint: fmt.Sprintf("%x", sha256.Sum256(der))},
	}
	store := &recoveryStore{}
	server := Server{keyBackups: application.NewKeyBackupService(store, nil, 65536), config: ServerConfig{MaxJSONBodyBytes: 1 << 20}}
	source, message := uuid.NewString(), uuid.NewString()
	wrapped, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, &private.PublicKey, make([]byte, 32), nil)
	if err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(wrapped)
	post := func(body map[string]any, status int) {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.WithValue(context.Background(), authContextKey{}, auth)
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/history/recovery", strings.NewReader(string(data)))
		w := httptest.NewRecorder()
		server.handleRestoreKeys(w, req)
		if w.Code != status {
			t.Fatalf("got HTTP %d, want %d", w.Code, status)
		}
	}
	item := map[string]string{"message_id": message, "key": key}
	body := map[string]any{"source_device_id": source, "target_fingerprint": auth.Device.Fingerprint, "keys": []any{item}}
	post(body, 200)
	if store.scope.TargetDeviceID != auth.Device.ID || store.scope.UserID != auth.User.ID || store.scope.SourceDeviceID != source || len(store.keys) != 1 || store.keys[0].Key != key {
		t.Fatal("wrong target or envelope")
	}
	store.keys = nil
	body["target_device_id"] = source
	post(body, 400)
	delete(body, "target_device_id")
	body["keys"] = []any{item, item}
	post(body, 400)
	body["keys"] = []any{item}
	item["key"] = base64.StdEncoding.EncodeToString(make([]byte, 384))
	post(body, 400)
	item["key"] = key
	body["target_fingerprint"] = "changed"
	post(body, 422)
	if store.keys != nil {
		t.Fatal("invalid request reached storage")
	}
}
