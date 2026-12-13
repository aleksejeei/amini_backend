# Amini backend

Backend мессенджера Amini на Go и PostgreSQL. Репозиторий содержит только серверную часть; frontend и клиентская криптография находятся вне этого репозитория.

Для разработчиков клиентов: [HTTP и WS по сценариям](docs/routes/README.md) → [обмен ключами и формат E2EE](docs/encryption.md) → [контрольные векторы](docs/e2ee-vectors.json). Отдельно: [переключение аккаунтов](docs/routes/auth.md) и [проверка совместимости iOS](docs/ios-review.md).

## Статус

Реализован backend MVP без legacy-совместимости:

- регистрация с обязательным consent и Argon2id-хешированием паролей;
- device-bound sessions, JWT access tokens и rotating opaque refresh tokens;
- refresh token reuse detection с отзывом session family;
- RSA-OAEP public key registry для устройств;
- encrypted direct и group messaging без plaintext-режима;
- exact-match per-device key envelopes и идемпотентность по `client_msg_id`;
- group roles, membership boundaries и fan-out validation;
- WebSocket auth внутри соединения, realtime delivery, statuses и presence;
- durable per-device sync stream через `GET /sync`;
- unread counters и neutral notifications без ciphertext/keys;
- export/delete пользователя и retention cleanup;
- admin/auditor roles, user lifecycle и append-only hash-chained audit;
- Prometheus-compatible `/metrics` для внутренней сети;
- encrypted backup/restore scripts и reverse-proxy deployment;
- security headers, strict CORS/Origin validation, body limits, timeouts и rate limiting.

bcrypt, старые API aliases, plaintext compatibility mode и миграция старых данных отсутствуют намеренно. БД должна создаваться по чистой MVP-схеме.

## Быстрый запуск

```bash
docker compose up --build -d
curl http://localhost:8000/healthz
```

Ожидаемый ответ: `{"status":"ok"}`.

Для HTTPS/WSS на сервере используется внешний reverse proxy; приложение доступно локально на `127.0.0.1:8000`.

Для разработки backend на хосте:

```bash
cp .env.example .env
docker compose up -d postgres
go run ./cmd/app
```

Подробности: [docs/run.md](docs/run.md).

> Если Docker volume содержит старую схему прототипа, приложение остановится с ошибкой legacy schema. Миграции старых данных нет; volume/БД нужно пересоздать.

## Основные endpoint'ы

Authentication/users/devices:

- `POST /register`, `POST /login`, `POST /auth/refresh`, `POST /logout`;
- `POST /auth/change-password`;
- `GET /users`, `GET /users/{user_id}/keys`;
- `GET /devices`, `POST /devices`, `PATCH /devices/{device_id}`, `DELETE /devices/{device_id}`.

Chats/messages/sync:

- `POST /groups`, `GET /groups`, `GET /groups/{chat_id}`;
- `POST /groups/{chat_id}/members`, `DELETE /groups/{chat_id}/members/{user_id}`, `PATCH /groups/{chat_id}/members/{user_id}`;
- `GET /chats`, `GET /chats/{chat_id}`, `PATCH /chats/{chat_id}/notifications`;
- `GET /history?chat_id=...` или `GET /history?to=...`;
- `GET /history/recovery`, `POST /history/recovery` — [перенос истории из резервной копии ключей](docs/routes/recovery.md);
- `GET /sync?since_seq=...`;
- `POST /files`, `GET /files/{file_id}`;
- `GET /push/config`, `POST /push/subscribe`, `DELETE /push/subscribe`;
- `PUT /devices/{device_id}/key-backup`, `GET /me/key-backups`, `DELETE /devices/{device_id}/key-backup`;
- `GET /ws`.

Privacy/admin/operations:

- `GET /me/export`, `DELETE /me`;
- `GET /admin/users`;
- `POST /admin/users/{user_id}/block`, `POST /admin/users/{user_id}/unblock`, `POST /admin/users/{user_id}/delete`;
- `GET /audit`, `GET /audit/verify`, `GET /admin/metrics`;
- `GET /healthz`, `GET /readyz`, `GET /metrics`.

## Backup

```bash
export BACKUP_PASSPHRASE='long-random-passphrase'
make backup
make restore-test BACKUP_FILE=backups/amini-<timestamp>.dump.enc RESTORE_DB=amini_restore_test
```

Backup шифруется passphrase и хранится 35 дней по умолчанию. Подробный restore drill: [docs/backup.md](docs/backup.md).

## Проверки

```bash
go test ./...
go vet ./...
go build ./cmd/app
docker compose config
```

Smoke-сценарий против запущенного backend:

```bash
make smoke
```

PostgreSQL integration tests пропускаются без disposable test database. Для запуска:

```bash
export AMINI_TEST_DATABASE_URL='postgres://amini:amini@localhost:5433/amini_test?sslmode=disable'
make test-integration
```

Тесты создают случайную схему внутри этой БД и удаляют её после выполнения.

## Документация

- [Запуск и конфигурация](docs/run.md)
- [Архитектура](docs/architecture.md)
- [Схема данных](docs/database.md)
- [Регистрация, вход и сессии](docs/routes/auth.md)
- [Пользователи, устройства и копии ключей](docs/routes/users.md)
- [Chats API](docs/routes/chats.md)
- [Messages/sync/privacy API](docs/routes/messages.md)
- [Admin/audit API](docs/routes/admin.md)
- [WebSocket protocol](docs/websocket.md)
- [Reverse proxy/TLS](docs/tls.md)
- [Backup/restore](docs/backup.md)

## Ограничения MVP

- realtime hub и in-memory rate limiting рассчитаны на один backend instance;
- серверный full-text search по содержимому сообщений невозможен в E2E-модели;
- новое устройство не получает старую историю без wrapped keys;
- QR verification, WAL/PITR и horizontal scaling вне текущего scope.
