# Amini backend

Backend мессенджера Amini на Go и PostgreSQL. Репозиторий содержит только серверную часть.

Итоговое MVP-ТЗ находится в [docs/TZ_AMINI_MVP.md](docs/TZ_AMINI_MVP.md) и имеет приоритет над предварительными DOCX-документами из `d/`.

## Текущий статус: этап 3

Сейчас реализована безопасная identity/session/device foundation без legacy-совместимости:

- регистрация с обязательным consent на обработку ПДн;
- Argon2id-хеширование паролей; bcrypt полностью отсутствует;
- строгая политика username/password;
- access JWT на 15 минут с claims `sub`, `sid`, `did`, `jti`;
- opaque refresh token в `HttpOnly; SameSite=Strict` cookie;
- rotation refresh token и revocation session family при reuse;
- idle/absolute session expiry;
- привязка сессий к устройствам;
- до 5 активных устройств на пользователя;
- RSA-OAEP public key registry с SHA-256 fingerprint;
- login throttling по username+IP;
- registration rate limiting по IP;
- append-only audit log с hash chain;
- единый error contract с `request_id`;
- `/healthz` и `/readyz`;
- поиск пользователей по префиксу username.

Дополнительно реализован чистый encrypted messaging contract для direct chats: детерминированные direct chats, ciphertext-only сообщения, exact-match per-device key envelopes, идемпотентность по `client_msg_id`, история с per-device filtering и WebSocket auth внутри соединения. Реализованы group chats, membership boundaries, durable per-device sync stream, unread/neutral notifications, export/delete и retention cleanup worker.

## Быстрый запуск

Полный локальный запуск backend и PostgreSQL в Docker:

```bash
docker compose up --build -d
```

Проверка:

```bash
curl http://localhost:8080/healthz
```

Ожидаемый ответ: `{"status":"ok"}`.

Для разработки backend на хосте используйте `cp .env.example .env`, `docker compose up -d postgres` и `go run ./cmd/app`. Подробности: [docs/run.md](docs/run.md).

> Важно: схема БД этапа 1 несовместима со старой схемой прототипа. Миграция старых данных не поддерживается. Если в Docker volume уже есть старая БД, приложение завершится с ошибкой legacy schema; для локальной разработки volume нужно пересоздать.

## Основные endpoint'ы

- `POST /register` — регистрация без auto-login;
- `POST /login` — вход, создание/привязка устройства и выдача access token;
- `POST /auth/refresh` — rotation refresh token и новый access token;
- `POST /logout` — отзыв текущей сессии;
- `POST /auth/change-password` — смена пароля и отзыв всех сессий;
- `GET /users?q=&limit=&cursor=` — поиск пользователей по префиксу;
- `GET /users/me` — текущий пользователь;
- `GET /users/{user_id}/keys` — активные публичные ключи устройств пользователя;
- `POST /devices` — замена ключа текущего session-bound устройства;
- `GET /devices` — список устройств текущего пользователя;
- `DELETE /devices/{device_id}` — отзыв устройства и его сессий;
- `POST /chats`, `GET /chats`, `GET /chats/{chat_id}` — direct chats;
- `POST /chats/{chat_id}/messages` — REST fallback отправки encrypted message;
- `GET /history?chat_id=...` — keyset pagination истории с per-device envelope filtering;
- `GET /ws` — WebSocket с auth внутри соединения;
- `GET /healthz`, `GET /readyz` — health endpoints.

## Документация

- [Итоговое MVP-ТЗ](docs/TZ_AMINI_MVP.md)
- [Запуск и конфигурация](docs/run.md)
- [Архитектура и модель работы](docs/architecture.md)
- [Схема данных PostgreSQL](docs/database.md)
- [HTTP API этапа 1](docs/routes/auth.md)
- [Chat routes](docs/routes/chats.md)
- [Message routes](docs/routes/messages.md)
- [WebSocket API](docs/websocket.md)

## Качество

```bash
go test ./...
go vet ./...
go build ./cmd/app
```
