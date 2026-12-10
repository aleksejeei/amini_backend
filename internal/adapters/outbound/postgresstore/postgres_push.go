package postgresstore

import (
	"context"
	"fmt"

	"amini/internal/domain"
)

func scanPushSubscription(scanner rowScanner) (domain.PushSubscription, error) {
	var subscription domain.PushSubscription
	err := scanner.Scan(&subscription.ID, &subscription.UserID, &subscription.DeviceID, &subscription.Endpoint, &subscription.P256DH, &subscription.Auth, &subscription.CreatedAt, &subscription.UpdatedAt)
	return subscription, err
}

const pushSubscriptionColumns = `id::text, user_id::text, device_id::text, endpoint, p256dh, auth, created_at, updated_at`

func (s *Store) UpsertPushSubscription(ctx context.Context, subscription domain.PushSubscription) (domain.PushSubscription, error) {
	stored, err := scanPushSubscription(s.pool.QueryRow(ctx, `
		INSERT INTO push_subscriptions (id, user_id, device_id, endpoint, p256dh, auth, created_at, updated_at)
		VALUES ($1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$7,$7)
		ON CONFLICT (device_id) DO UPDATE SET
			endpoint = EXCLUDED.endpoint,
			p256dh = EXCLUDED.p256dh,
			auth = EXCLUDED.auth,
			updated_at = now()
		RETURNING `+pushSubscriptionColumns,
		subscription.ID, subscription.UserID, subscription.DeviceID, subscription.Endpoint, subscription.P256DH, subscription.Auth, subscription.CreatedAt,
	))
	if err != nil {
		if isUniqueViolation(err) {
			return domain.PushSubscription{}, domain.ErrConflict
		}
		return domain.PushSubscription{}, fmt.Errorf("upsert push subscription: %w", err)
	}
	return stored, nil
}

func (s *Store) ListPushSubscriptionsByUser(ctx context.Context, userID string) ([]domain.PushSubscription, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+pushSubscriptionColumns+`
		FROM push_subscriptions
		WHERE user_id = $1::uuid
		ORDER BY created_at
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list push subscriptions: %w", err)
	}
	defer rows.Close()
	items := make([]domain.PushSubscription, 0)
	for rows.Next() {
		item, err := scanPushSubscription(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) DeletePushSubscription(ctx context.Context, deviceID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM push_subscriptions WHERE device_id = $1::uuid`, deviceID)
	if err != nil {
		return fmt.Errorf("delete push subscription: %w", err)
	}
	return nil
}

func (s *Store) DeletePushSubscriptionByEndpoint(ctx context.Context, endpoint string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM push_subscriptions WHERE endpoint = $1`, endpoint)
	if err != nil {
		return fmt.Errorf("delete push subscription by endpoint: %w", err)
	}
	return nil
}
