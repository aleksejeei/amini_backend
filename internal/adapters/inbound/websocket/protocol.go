package websocket

import "encoding/json"

const (
	wsEventChat          = "chat"
	wsEventMessage       = "message"
	wsEventMessageSaved  = "message_saved"
	wsEventMessageStatus = "message_status"
	wsEventStatusUpdate  = "status_update"
	wsEventSyncChat      = "sync_chat"
	wsEventSyncResult    = "sync_result"
	wsEventSetPublicKey  = "set_pubkey"
	wsEventGetPublicKey  = "get_pubkey"
	wsEventPublicKey     = "pubkey"
	wsEventPresence      = "presence"
	wsEventOnlineList    = "online_list"
	wsEventPing          = "ping"
	wsEventPong          = "pong"
	wsEventError         = "error"
)

type wsInboundEnvelope struct {
	Type      string          `json:"type"`
	RequestID string          `json:"request_id,omitempty"`
	Data      json.RawMessage `json:"data"`
}

type wsOutboundEnvelope struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id,omitempty"`
	Data      any    `json:"data,omitempty"`
}

func newWSOutbound(eventType, requestID string, data any) wsOutboundEnvelope {
	return wsOutboundEnvelope{
		Type:      eventType,
		RequestID: requestID,
		Data:      data,
	}
}

type wsErrorData struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
