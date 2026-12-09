package websocket

import "encoding/json"

type inboundEvent struct {
	Type    string          `json:"type"`
	Token   string          `json:"token,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type outgoingEvent struct {
	Type    string `json:"type"`
	Payload any    `json:"payload,omitempty"`
}

type errorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type messagePayload struct {
	ChatID      string              `json:"chat_id"`
	To          string              `json:"to"`
	ClientMsgID string              `json:"client_msg_id"`
	Type        string              `json:"type"`
	Ciphertext  string              `json:"ciphertext"`
	IV          string              `json:"iv"`
	Keys        []messageKeyPayload `json:"keys"`
	Mentions    []string            `json:"mentions"`
}

type messageKeyPayload struct {
	DeviceID   string `json:"device_id"`
	WrappedKey string `json:"wrapped_key"`
	Algorithm  string `json:"algorithm"`
}

type ackPayload struct {
	MessageID string `json:"message_id"`
}

type readPayload struct {
	ChatID  string `json:"chat_id"`
	UpToSeq int64  `json:"up_to_seq"`
}
