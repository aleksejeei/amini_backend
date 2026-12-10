package application

import (
	"encoding/base64"
	"strings"
	"testing"

	"amini/internal/domain"

	"github.com/google/uuid"
)

func validMessageInput() SendMessageInput {
	return SendMessageInput{
		ClientMsgID: uuid.NewString(),
		Type:        "text",
		Data:        base64.StdEncoding.EncodeToString([]byte("0123456789abcdef")),
		IV:          base64.StdEncoding.EncodeToString([]byte("123456789012")),
		Keys: []domain.MessageKeyInput{{
			DeviceID: uuid.NewString(),
			Key:      base64.StdEncoding.EncodeToString(make([]byte, 256)),
		}},
	}
}

func TestValidateEncryptedMessageInputAcceptsValidEnvelope(t *testing.T) {
	if violations := validateEncryptedMessageInput(validMessageInput()); len(violations) != 0 {
		t.Fatalf("expected valid encrypted envelope, got violations: %#v", violations)
	}
}

func TestValidateEncryptedMessageInputRejectsInvalidIV(t *testing.T) {
	input := validMessageInput()
	input.Data = base64.StdEncoding.EncodeToString([]byte("plain"))
	input.IV = base64.StdEncoding.EncodeToString([]byte("short"))
	violations := validateEncryptedMessageInput(input)
	fields := make(map[string]bool)
	for _, violation := range violations {
		fields[violation.Field] = true
	}
	if !fields["iv"] {
		t.Fatalf("expected iv violation, got %#v", violations)
	}
}

func TestValidateEncryptedMessageInputRejectsOversizedEnvelope(t *testing.T) {
	input := validMessageInput()
	input.Data = base64.StdEncoding.EncodeToString(make([]byte, 16*1024+1))
	violations := validateEncryptedMessageInput(input)
	found := false
	for _, violation := range violations {
		found = found || strings.Contains(violation.Reason, "too large")
	}
	if !found {
		t.Fatalf("expected envelope size violation, got %#v", violations)
	}
}

func TestExactKeyDevicesRequiresExactActiveSet(t *testing.T) {
	first := uuid.NewString()
	second := uuid.NewString()
	keys := []domain.MessageKeyInput{{DeviceID: first}, {DeviceID: second}}
	if !exactKeyDevices(keys, map[string]bool{first: true, second: true}) {
		t.Fatal("expected exact device set to match")
	}
	if exactKeyDevices(keys[:1], map[string]bool{first: true, second: true}) {
		t.Fatal("missing device must not match")
	}
	if exactKeyDevices(keys, map[string]bool{first: true}) {
		t.Fatal("extra device must not match")
	}
	keys[1].DeviceID = first
	if exactKeyDevices(keys, map[string]bool{first: true, second: true}) {
		t.Fatal("duplicate device must not match")
	}
}

func TestBuildMessageDeviceEventsUsesDeviceSpecificPayloads(t *testing.T) {
	sender := uuid.NewString()
	recipient := uuid.NewString()
	senderDevice := uuid.NewString()
	otherSenderDevice := uuid.NewString()
	recipientDevice := uuid.NewString()
	stored := domain.StoredMessage{
		Message: domain.Message{
			ID: uuid.NewString(), ChatID: uuid.NewString(), SenderID: sender, SenderDeviceID: senderDevice,
			ClientMsgID: uuid.NewString(), Seq: 7, Type: "text", Data: "data", IV: "iv",
		},
		Keys: []domain.MessageKey{
			{MessageID: "m", UserID: sender, DeviceID: senderDevice, Key: "sender-key"},
			{MessageID: "m", UserID: sender, DeviceID: otherSenderDevice, Key: "other-sender-key"},
			{MessageID: "m", UserID: recipient, DeviceID: recipientDevice, Key: "recipient-key"},
		},
	}
	events := buildMessageDeviceEvents(stored, sender, senderDevice)
	byType := make(map[string]domain.NewDeviceEventRecord)
	notificationCount := 0
	for _, event := range events {
		if event.DeviceID == senderDevice {
			t.Fatal("sending device must not receive a redundant sync event")
		}
		if event.EventType == "notification" {
			notificationCount++
			continue
		}
		byType[event.EventType] = event
	}
	if notificationCount != 1 {
		t.Fatalf("expected one neutral notification, got %d", notificationCount)
	}
	if byType["message_sync"].DeviceID != otherSenderDevice {
		t.Fatalf("expected message_sync for other sender device, got %#v", events)
	}
	if byType["message"].DeviceID != recipientDevice {
		t.Fatalf("expected message for recipient device, got %#v", events)
	}
	if strings.Contains(string(byType["message"].Payload), "other-sender-key") || !strings.Contains(string(byType["message"].Payload), "recipient-key") {
		t.Fatalf("recipient payload must contain only recipient wrapped key: %s", byType["message"].Payload)
	}
}
