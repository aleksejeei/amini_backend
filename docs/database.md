# Database schema v1.1

Схема — clean-slate breaking rewrite. Старые БД не мигрируются: migration runner проверяет shape/checksum и останавливается с требованием recreate database/volume.

Ключевые сущности:

- `users` — UUID id, normalized unique username, Argon2id `password_hash`, status/role, consent metadata;
- `devices` — UUID id, optional nullable `pubkey`/`fingerprint` для двухшагового lifecycle, revocation timestamps;
- `auth_sessions` — absolute expiry only; idle TTL не используется;
- `refresh_tokens` — только SHA-256 `token_hash`, rotation через `used_at`/`replaced_by_token_id`;
- `chats` — `id VARCHAR(64)`: UUID для groups, SHA-256 hex для deterministic direct chats;
- `messages` — UUID id, global `seq` из `app_seq`, encrypted `data`, IV, mentions, unique `(sender_device_id,client_msg_id)`;
- `message_keys` — per-device opaque `key`, algorithm fixed `RSA-OAEP-SHA-256`; миграция `0002_history_recovery.sql` добавляет `restored` (по умолчанию `false`). При повторе отправки сравниваются только исходные конверты. Уникальность `(message_id, device_id)` общая для обоих видов;
- `device_events` — transactional outbox per device, sparse global sequence;
- `files` — metadata encrypted blobs; blob bytes хранятся в `FILE_STORAGE_DIR`, не в БД;
- `push_subscriptions` — endpoint/p256dh/auth, endpoint не логируется;
- `key_backups` — encrypted BYTEA blob per device;
- `audit_log` — append-only hash chain, update/delete запрещены trigger'ами.

Время внутри БД — `TIMESTAMPTZ`; внешний JSON contract — Unix milliseconds UTC.
