# Запуск и конфигурация backend Amini

## Требования

Для полного локального запуска в контейнерах достаточно Docker и Docker Compose. Go и PostgreSQL на хосте нужны только для разработки без контейнеризации backend.

## Быстрый старт в Docker

```bash
docker compose up --build -d
docker compose ps
curl http://localhost:8080/healthz
```

Ожидаемый ответ:

```json
{"status":"ok"}
```

Backend опубликован на `127.0.0.1:8080`, PostgreSQL — на `127.0.0.1:5433`. Миграции применяются автоматически при старте backend.

Полезные команды:

```bash
docker compose logs -f app
docker compose logs -f postgres
docker compose restart app
docker compose up --build -d
docker compose down
```

Данные PostgreSQL сохраняются в named volume `amini-postgres-data`.

### Несовместимость со старой БД

Текущая схема является чистой MVP-схемой без миграции старых данных. Если volume содержит старую схему прототипа, backend остановится с ошибкой `legacy database schema detected`. Для локальной разработки пересоздайте БД/volume. Это разрушит старые локальные данные, поэтому выполняйте только осознанно:

```bash
docker compose down
docker volume rm amini_backend_amini-postgres-data
docker compose up --build -d
```

## Запуск backend на хосте

```bash
cp .env.example .env
docker compose up -d postgres
go run ./cmd/app
```

Проверка:

```bash
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
```

## Конфигурация

Конфигурация читается из переменных окружения. `.env` загружается автоматически; уже установленные переменные окружения имеют приоритет.

| Переменная | Default | Назначение |
|---|---:|---|
| `APP_ENV` | `development` | `development` или `production`. |
| `HTTP_ADDR` | `:8080` | Адрес HTTP-сервера. |
| `DATABASE_URL` | локальный PostgreSQL | DSN PostgreSQL. Альтернативно поддерживается `DB_DSN`. |
| `JWT_SECRET` | `dev-only-secret-change-me` | Секрет HS256-подписи access JWT. В production обязателен, минимум 32 байта. |
| `ACCESS_TTL` | `15m` | TTL access token. Не может превышать 15 минут. |
| `SESSION_IDLE_TTL` | `8h` | Idle expiry session. Не может превышать 8 часов. |
| `SESSION_ABSOLUTE_TTL` | `12h` | Absolute expiry session. Не может превышать 12 часов. |
| `ARGON2_MEMORY_KIB` | `65536` | Память Argon2id в KiB. |
| `ARGON2_ITERATIONS` | `3` | Число итераций Argon2id. |
| `ARGON2_PARALLELISM` | `2` | Parallelism Argon2id, 1–16. |
| `PASSWORD_DENYLIST` | пусто | Дополнительные запрещённые пароли через запятую. |
| `COOKIE_SECURE` | `false` в development, `true` в production | Флаг `Secure` для refresh-cookie. В production обязан быть `true`. |
| `ALLOWED_ORIGINS` | пусто | Разрешённые Origin через запятую. Пустое значение разрешает все Origin только в development. |
| `TRUST_PROXY_HEADERS` | `false` | Доверять `X-Forwarded-For`/`X-Real-IP` при определении IP. Включать только за доверенным reverse proxy. |
| `REGISTRATION_RATE_LIMIT` | `10` | Максимум регистраций с IP за окно. |
| `REGISTRATION_WINDOW` | `1h` | Окно registration rate limit. |
| `LOGIN_MAX_ATTEMPTS` | `5` | Число неуспешных попыток входа до блокировки. |
| `LOGIN_WINDOW` | `15m` | Окно подсчёта неуспешных попыток. |
| `LOGIN_LOCKOUT` | `15m` | Длительность блокировки входа. |
| `WS_AUTH_TIMEOUT` | `5s` | Время ожидания первого WebSocket `auth` события. |
| `MAX_JSON_BODY_BYTES` | `1048576` | Максимальный размер JSON request body. |

## Smoke-сценарий authentication

После запуска можно проверить основной flow. Для login требуется RSA public key в формате SPKI Base64. Пример генерации тестового ключа:

```bash
openssl genrsa -out /tmp/amini-device.pem 2048
openssl rsa -in /tmp/amini-device.pem -pubout -outform DER 2>/dev/null | base64 -w0
```

Регистрация не выполняет auto-login:

```bash
curl -i -X POST http://localhost:8080/register \
  -H 'Content-Type: application/json' \
  -d '{"username":"alex","password":"N0thEncountered!","consent":{"accepted":true,"policy_version":"1.0"}}'
```

Login с новым устройством сохраняет refresh-cookie в `cookies.txt`:

```bash
curl -i -c cookies.txt -X POST http://localhost:8080/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"alex","password":"N0thEncountered!","device":{"name":"local-cli","public_key":"<SPKI_BASE64>","key_algorithm":"RSA-OAEP-SHA-256"}}'
```

Refresh использует только cookie:

```bash
curl -i -b cookies.txt -c cookies.txt -X POST http://localhost:8080/auth/refresh
```

Logout требует access token:

```bash
curl -i -X POST http://localhost:8080/logout \
  -H 'Authorization: Bearer <ACCESS_TOKEN>'
```

## Качество

```bash
make docker-up
make docker-down
make docker-logs
make db-up
make run
make build
go test ./...
go vet ./...
go build ./cmd/app
```

## Production-примечания

- задайте уникальный случайный `JWT_SECRET` минимум 32 байта;
- используйте HTTPS и `COOKIE_SECURE=true`;
- явно ограничьте `ALLOWED_ORIGINS`;
- включайте `TRUST_PROXY_HEADERS=true` только за доверенным reverse proxy;
- используйте отдельного пользователя PostgreSQL с минимальными правами;
- не логируйте пароли, токены, ключи и ciphertext;
- настройте централизованные логи, метрики и backup перед эксплуатацией.
