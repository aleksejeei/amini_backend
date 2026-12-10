package websocket

import "encoding/json"

type inboundEvent struct {
	Type    string          `json:"type"`
	ID      string          `json:"id,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type outgoingEvent struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Payload any    `json:"payload"`
}

type errorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type authPayload struct {
	Token string `json:"token"`
}

type messagePayload struct {
	ChatID      string              `json:"chat_id"`
	To          string              `json:"to"`
	ClientMsgID string              `json:"client_msg_id"`
	Type        string              `json:"type"`
	Data        string              `json:"data"`
	IV          string              `json:"iv"`
	Keys        []messageKeyPayload `json:"keys"`
	Mentions    []string            `json:"mentions"`
}

type messageKeyPayload struct {
	DeviceID string `json:"device_id"`
	Key      string `json:"key"`
}

type ackPayload struct {
	MessageID string `json:"message_id"`
}

type readPayload struct {
	ChatID        string `json:"chat_id"`
	UpToMessageID string `json:"up_to_message_id"`
}

type getPubkeyPayload struct {
	UserID string `json:"user_id"`
}

type setPubkeyPayload struct {
	PublicKey string `json:"pubkey"`
}
