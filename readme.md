# Amini backend

Backend-прототип мессенджера Amini на Go и PostgreSQL. Репозиторий содержит только серверную часть.

## Реализовано

- регистрация и вход по `username`/`password`;
- bcrypt-хеширование паролей;
- JWT-аутентификация со сроком действия 72 часа по умолчанию;
- список пользователей и публикация публичных ключей;
- создание личных чатов без дубликатов;
- базовое создание групповых чатов с realtime-уведомлением участников;
- отправка и realtime-доставка сообщений через WebSocket;
- сохранение сообщений в PostgreSQL до попытки доставки;
- incremental-синхронизация переписки по `seq`;
- статусы `sent`, `delivered`, `read` с read-up-to семантикой;
- presence и список пользователей в сети;
- идемпотентная повторная отправка по `client_message_id`;
- opaque `payload`, метаданные шифрования и key envelopes для последующего добавления E2E-шифрования.

## Быстрый запуск

Полный локальный запуск backend и PostgreSQL в Docker:

```bash
docker compose up --build -d
```

Проверка:

```bash
curl http://localhost:8080/health
```

Ожидаемый ответ: `{"status":"ok"}`.

Для разработки backend на хосте используйте `cp .env.example .env`, `docker compose up -d postgres` и `go run ./cmd/app`. Подробности: [docs/run.md](docs/run.md).

## Документация

### Общее

- [Запуск и конфигурация](docs/run.md)
- [Архитектура и модель работы](docs/architecture.md)
- [Схема данных PostgreSQL](docs/database.md)
- [WebSocket API и протокол событий](docs/websocket.md)

### REST routes

- [Auth routes: регистрация и вход](docs/routes/auth.md)
- [User routes: пользователи и публичные ключи](docs/routes/users.md)
- [Chat routes: личные и групповые чаты](docs/routes/chats.md)
- [Message routes: история и синхронизация](docs/routes/messages.md)

## Основные endpoint'ы

- `POST /register` — регистрация;
- `POST /login` — вход и выдача JWT;
- `GET /users` — список пользователей;
- `POST /chats/direct` — создать или получить личный чат;
- `POST /chats/group` — создать групповой чат;
- `GET /chats` — список чатов текущего пользователя;
- `GET /chats/{chat_id}/messages` — история;
- `GET /chats/{chat_id}/sync` — incremental sync;
- `GET /history?to=<user_id>` — compatibility endpoint из ТЗ;
- `GET /ws?token=<jwt>` — WebSocket для realtime-чатов.

## Ограничения текущего прототипа

Шифрование сообщений пока не выполняется: plaintext передаётся с `encryption.algorithm="none"`. При этом API и схема БД уже поддерживают opaque ciphertext, метаданные шифрования, публичные ключи и per-user key envelopes.

Presence и WebSocket-подключения хранятся в памяти одного процесса. Для горизонтального масштабирования потребуется внешний broker (Redis/NATS/Kafka) и доработка доставки между экземплярами backend.
