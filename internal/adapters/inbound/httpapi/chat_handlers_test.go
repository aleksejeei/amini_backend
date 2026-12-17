package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSetChatNotificationsRequiresExplicitMuted(t *testing.T) {
	server := Server{config: ServerConfig{MaxJSONBodyBytes: 1024}}
	for _, body := range []string{`{}`, `{"muted":null}`} {
		request := httptest.NewRequest(http.MethodPatch, "/chats/chat-id/notifications", strings.NewReader(body))
		request.SetPathValue("chatID", "ffffffff-ffff-4fff-8fff-ffffffffffff")
		response := httptest.NewRecorder()

		server.handleSetChatNotifications(response, request)

		if response.Code != http.StatusBadRequest {
			t.Fatalf("body %s: status=%d, want %d (missing/null muted must not silently enable notifications)", body, response.Code, http.StatusBadRequest)
		}
		if !strings.Contains(response.Body.String(), `"field":"muted"`) {
			t.Fatalf("body %s: expected muted validation failure, got %s", body, response.Body.String())
		}
	}
}
