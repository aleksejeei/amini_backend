package application

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"amini/internal/domain"

	"github.com/google/uuid"
)

type PushService struct {
	repo   domain.PushRepository
	sender domain.PushSender
	jobs   chan pushJob
}

type pushJob struct {
	subscription domain.PushSubscription
	payload      []byte
}

type PushSubscribeInput struct {
	UserID   string
	DeviceID string
	Endpoint string
	P256DH   string
	Auth     string
}

func NewPushService(repo domain.PushRepository, sender domain.PushSender) *PushService {
	return &PushService{repo: repo, sender: sender, jobs: make(chan pushJob, 512)}
}

func (s *PushService) Start(ctx context.Context, workers int) {
	if workers <= 0 {
		workers = 2
	}
	for i := 0; i < workers; i++ {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case job := <-s.jobs:
					if s.sender == nil {
						continue
					}
					sendCtx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
					var err error
					for attempt := 0; attempt < 3; attempt++ {
						err = s.sender.Send(sendCtx, job.subscription, job.payload)
						if err == nil || errors.Is(err, domain.ErrPushSubscriptionGone) || sendCtx.Err() != nil {
							break
						}
						if attempt < 2 {
							time.Sleep(time.Duration(attempt+1) * time.Second)
						}
					}
					cancel()
					if errors.Is(err, domain.ErrPushSubscriptionGone) {
						_ = s.repo.DeletePushSubscriptionByEndpoint(context.Background(), job.subscription.Endpoint)
					}
				}
			}
		}()
	}
}

func (s *PushService) Subscribe(ctx context.Context, input PushSubscribeInput) (domain.PushSubscription, error) {
	endpoint := strings.TrimSpace(input.Endpoint)
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || len(endpoint) > 2048 {
		return domain.PushSubscription{}, domain.NewValidationError("endpoint", "must be an absolute HTTPS endpoint")
	}
	if err := validateBase64URLPart(input.P256DH, "keys.p256dh", 65); err != nil {
		return domain.PushSubscription{}, err
	}
	if err := validateBase64URLPart(input.Auth, "keys.auth", 16); err != nil {
		return domain.PushSubscription{}, err
	}
	return s.repo.UpsertPushSubscription(ctx, domain.PushSubscription{
		ID: uuid.NewString(), UserID: input.UserID, DeviceID: input.DeviceID,
		Endpoint: endpoint, P256DH: strings.TrimSpace(input.P256DH), Auth: strings.TrimSpace(input.Auth), CreatedAt: time.Now().UTC(),
	})
}

func validateBase64URLPart(value, field string, decodedLength int) error {
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(value))
	if err != nil || len(decoded) != decodedLength {
		return domain.NewValidationError(field, "must be valid base64url key material")
	}
	if field == "keys.p256dh" {
		if _, err := ecdh.P256().NewPublicKey(decoded); err != nil {
			return domain.NewValidationError(field, "must be an uncompressed P-256 point")
		}
	}
	return nil
}

func (s *PushService) Unsubscribe(ctx context.Context, deviceID string) error {
	return s.repo.DeletePushSubscription(ctx, deviceID)
}

func (s *PushService) NotifyNewMessage(ctx context.Context, stored domain.StoredMessage, members []domain.ChatMember) {
	if s.sender == nil {
		return
	}
	mentions := parseMentionIDs(stored.Message.Mentions)
	payload, err := json.Marshal(map[string]any{
		"type":       "message",
		"title":      "Новое сообщение",
		"chat_id":    stored.Message.ChatID,
		"message_id": stored.Message.ID,
	})
	if err != nil {
		return
	}
	notified := make(map[string]bool)
	for _, member := range members {
		if member.UserID == stored.Message.SenderID || notified[member.UserID] {
			continue
		}
		notified[member.UserID] = true
		if member.NotificationsMuted && !mentions[member.UserID] {
			continue
		}
		subscriptions, err := s.repo.ListPushSubscriptionsByUser(ctx, member.UserID)
		if err != nil {
			continue
		}
		for _, subscription := range subscriptions {
			job := pushJob{subscription: subscription, payload: payload}
			select {
			case s.jobs <- job:
			default:
			}
		}
	}
}

func parseMentionIDs(raw json.RawMessage) map[string]bool {
	result := make(map[string]bool)
	var mentions []string
	if json.Unmarshal(raw, &mentions) == nil {
		for _, mention := range mentions {
			result[mention] = true
		}
	}
	return result
}
