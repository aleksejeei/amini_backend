package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandlePushConfig(t *testing.T) {
	const vapidPublicKey = "BMCqOstNQ5dZZouqS5PoDd9XsmTzVotPWqvQaYO_rK_qLCaoGkhjy34kvnsF60zz6BNbSmFPAsZcXBuuKaOmGLE"
	tests := []struct {
		name            string
		enabled         bool
		expectPublicKey bool
	}{
		{name: "push enabled", enabled: true, expectPublicKey: true},
		{name: "push disabled", enabled: false, expectPublicKey: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := Server{config: ServerConfig{PushEnabled: test.enabled, VAPIDPublicKey: vapidPublicKey}}
			request := httptest.NewRequest(http.MethodGet, "/push/config", nil)
			response := httptest.NewRecorder()

			server.handlePushConfig(response, request)

			if response.Code != http.StatusOK {
				t.Fatalf("status=%d, want %d", response.Code, http.StatusOK)
			}
			var body pushConfigResponse
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if body.Enabled != test.enabled {
				t.Fatalf("enabled=%v, want %v", body.Enabled, test.enabled)
			}
			if test.expectPublicKey {
				if body.VAPIDPublicKey == nil || *body.VAPIDPublicKey != vapidPublicKey {
					t.Fatalf("vapid_public_key=%v, want %q", body.VAPIDPublicKey, vapidPublicKey)
				}
			} else {
				if body.VAPIDPublicKey != nil {
					t.Fatalf("vapid_public_key=%q, want null", *body.VAPIDPublicKey)
				}
				if !strings.Contains(response.Body.String(), `"vapid_public_key":null`) {
					t.Fatalf("response does not contain explicit null vapid_public_key: %s", response.Body.String())
				}
			}
		})
	}
}
