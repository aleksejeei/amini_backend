# Схема данных PostgreSQL

Миграция `0001_init.sql` создаёт чистую MVP-схему. Обратная совместимость со старой схемой прототипа и миграция старых данных не поддерживаются.

## Identity и security tables

### `users`

Хранит учётные записи:

- `id` — UUID/string primary key;
- `username` — исходный регистр;
- `username_normalized` — lowercase-форма для уникальности и поиска;
- `password_hash` — только Argon2id PHC string;
- `status` — `active`, `blocked`, `deleted`;
- `role` — `user`, `admin`, `auditor`;
- `consent_policy_version`, `consent_at` — согласие на обработку ПДн;
- timestamps создания/обновления/удаления.

Уникальность username обеспечивается `users_username_normalized_key`.

### `devices`

Устройства пользователей:

- публичный ключ SPKI Base64;
- `key_algorithm = RSA-OAEP-SHA-256`;
- SHA-256 fingerprint;
- `last_seen_at`;
- `revoked_at` для отзыва.

Активное устройство — устройство с `revoked_at IS NULL`. Лимит 5 активных устройств enforced application/transaction logic.

### `auth_sessions`

Сессии доступа:

- привязка к `user_id` и `device_id`;
- `idle_expires_at` и `absolute_expires_at`;
- `revoked_at`/`revoke_reason`;
- технические `ip` и `user_agent`.

Access JWT содержит `sid` и `did`, поэтому middleware проверяет не только подпись JWT, но и актуальное состояние session/device/user в БД.

### `refresh_tokens`

Хранит только hash refresh token:

- `token_hash` unique;
- `expires_at`;
- `used_at` для rotation detection;
- `replaced_by_token_id`;
- `revoked_at`.

Raw refresh token в БД не сохраняется.

### `login_attempts`

Техническая таблица throttling входа по `username_normalized + ip`. Используется только для rate limiting; security events дополнительно попадают в audit log.

## Audit

### `audit_log`

Append-only hash-chained журнал:

- `entry_sequence`;
- actor user/device;
- `event_type`, `object_type`, `object_id`;
- `result`;
- source/request metadata;
- `metadata JSONB`;
- `previous_hash`, `entry_hash`.

Trigger'ы запрещают UPDATE и DELETE. Запись сериализуется advisory lock, поэтому chain не образует параллельных веток.

В audit log запрещено записывать пароли, password hashes, access/refresh tokens, private keys, plaintext и ciphertext сообщений.

## Messaging tables

Таблицы используются реализованным encrypted messaging/sync backend.

### `chats`

- `type = direct|group`;
- `direct_key` для детерминированного личного чата без дубликатов;
- `title` только для групп.

### `chat_members`

- роль `owner`, `admin`, `member`;
- `joined_at`, `left_at`;
- `visible_from_seq` для границы видимости истории;
- `last_read_seq` для read-up-to семантики.

### `messages`

Хранит только encrypted message envelope:

- `sender_device_id`;
- `client_msg_id`;
- `chat_seq`;
- `type = text`;
- `ciphertext`;
- `iv`;
- `mentions JSONB`.

Уникальность идемпотентности: `(sender_device_id, client_msg_id)`. Уникальность порядка в чате: `(chat_id, chat_seq)`.

### `message_keys`

Per-device wrapped keys:

- `message_id`;
- `device_id`;
- `user_id` — денормализация для deletion/export;
- `wrapped_key`;
- `algorithm = RSA-OAEP-SHA-256`.

### `message_statuses`

Per-user статусы `sent`, `delivered`, `read`.

### `device_sync_counters` и `device_events`

Per-device sync stream:

- у каждого устройства монотонный `sync_seq`;
- события адресованы конкретному устройству;
- payload не должен раскрывать wrapped keys других устройств.

## Data deletion

### `deletion_requests`

Workflow удаления пользователя:

- `requested_at`;
- `purge_after`;
- `status = pending|completed`;
- `completed_at`.

Purge device keys/key envelopes выполняется retention worker после `purge_after`. Audit log намеренно не входит в automatic deletion, чтобы сохранить append-only гарантии MVP.

## Migration guard

При старте backend проверяет, не является ли существующая таблица `users` legacy-схемой. Если legacy schema обнаружена, приложение не пытается мигрировать данные и завершается с явной ошибкой. Это сделано намеренно, чтобы не смешивать старые plaintext/per-user-key допущения с чистой MVP-моделью.
