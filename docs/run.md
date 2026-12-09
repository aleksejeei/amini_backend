# Запуск и конфигурация backend Amini

## Требования

Для полного локального запуска достаточно Docker и Docker Compose. Go нужен для разработки и запуска тестов на хосте.

## Быстрый старт в Docker

```bash
docker compose up --build -d
docker compose ps
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
```

Backend опубликован на `127.0.0.1:8080`, PostgreSQL — на `127.0.0.1:5433`. Миграции применяются автоматически при старте.

Полезные команды:

```bash
make docker-up
make docker-down
make docker-logs
make db-up
make run
make build
```

## HTTPS/WSS profile

```bash
docker compose --profile tls up --build -d
```

Production-настройка домена и TLS описана в [tls.md](tls.md).

## Конфигурация

Все переменные можно задать через environment или `.env`; `.env.example` содержит актуальный шаблон.

| Переменная | Default | Назначение |
|---|---:|---|
| `APP_ENV` | `development` | `development` или `production`. |
| `HTTP_ADDR` | `:8080` | Listen address backend. |
| `DATABASE_URL` | local compose DSN | PostgreSQL DSN. В production обязателен явно. |
| `JWT_SECRET` | development secret | HMAC secret для access JWT. В production минимум 32 байта. |
| `ACCESS_TTL` | `15m` | TTL access JWT; не больше 15 минут. |
| `SESSION_IDLE_TTL` | `8h` | Idle expiry session. |
| `SESSION_ABSOLUTE_TTL` | `12h` | Absolute expiry session. |
| `ARGON2_MEMORY_KIB` | `65536` | Argon2id memory. |
| `ARGON2_ITERATIONS` | `3` | Argon2id iterations. |
| `ARGON2_PARALLELISM` | `2` | Argon2id parallelism, 1–16. |
| `PASSWORD_DENYLIST` | пусто | CSV дополнительных запрещённых паролей. |
| `COOKIE_SECURE` | production-dependent | Secure flag refresh-cookie. В production обязателен `true`. |
| `ALLOWED_ORIGINS` | пусто | CSV строгих HTTP origins. В production обязателен; wildcard запрещён. |
| `TRUST_PROXY_HEADERS` | `false` | Доверять `X-Forwarded-For`/`X-Real-IP` только за trusted proxy. |
| `REGISTRATION_RATE_LIMIT` | `10` | Регистраций с IP за окно. |
| `REGISTRATION_WINDOW` | `1h` | Окно registration rate limit. |
| `HTTP_RATE_LIMIT` | `300` | Общий HTTP rate limit per IP. |
| `HTTP_RATE_WINDOW` | `1m` | Окно общего HTTP rate limit. |
| `LOGIN_MAX_ATTEMPTS` | `5` | Failed login attempts до throttling. |
| `LOGIN_WINDOW` | `15m` | Окно подсчёта failed login. |
| `LOGIN_LOCKOUT` | `15m` | Длительность lockout. |
| `WS_AUTH_TIMEOUT` | `5s` | Время ожидания первого WebSocket auth event. |
| `MAX_JSON_BODY_BYTES` | `1048576` | Максимальный JSON request body. |
| `METRICS_ALLOWED_CIDRS` | private/loopback | CIDR allowlist для `/metrics`; `0.0.0.0/0` запрещён в production. |
| `ADMIN_BOOTSTRAP_USERNAME` | пусто | Одноразово повышает существующего active пользователя до `admin`. |
| `MESSAGE_RETENTION` | `8760h` | Retention сообщений, default 365 дней. |
| `DEVICE_EVENT_RETENTION` | `720h` | Retention sync events, default 30 дней. |
| `SESSION_RETENTION_GRACE` | `720h` | Хранение expired sessions/refresh tokens, default 30 дней. |
| `AMINI_DOMAIN` | `localhost` | Домен для Caddy profile. |

Duration values используют Go format: `15m`, `8h`, `720h`.

## Admin bootstrap

Роли хранятся в `users.role`. Для первого администратора:

1. зарегистрируйте пользователя;
2. установите `ADMIN_BOOTSTRAP_USERNAME=<username>`;
3. перезапустите backend;
4. после успешного повышения удалите переменную.

Операция фиксируется в audit log. Дальнейшие admin/auditor назначения в MVP выполняются SQL-оператором в БД; отдельный UI управления ролями не входит в backend scope.

## Smoke test

Против запущенного backend:

```bash
make smoke
```

Сценарий проверяет health/readiness, register/login/refresh, direct chat, structurally valid encrypted envelope, per-device history, sync events и logout. Random wrapped keys используются только потому, что backend проверяет структуру envelope, но не участвует в клиентской криптографии.

## PostgreSQL integration tests

```bash
export AMINI_TEST_DATABASE_URL='postgres://amini:amini@localhost:5433/amini_test?sslmode=disable'
make test-integration
```

Имя БД обязано содержать `test`. Тесты создают случайную изолированную schema и удаляют её после завершения.

## Backup/restore

```bash
export BACKUP_PASSPHRASE='long-random-backup-passphrase'
make backup
make restore-test BACKUP_FILE=backups/amini-<timestamp>.dump.enc RESTORE_DB=amini_restore_test
```

Подробности и restore drill checklist: [backup.md](backup.md).

## Production checklist

- `APP_ENV=production`;
- уникальный `JWT_SECRET` минимум 32 байта;
- `DATABASE_URL` задан явно;
- `COOKIE_SECURE=true`;
- `ALLOWED_ORIGINS` содержит только точные HTTPS origins;
- `TRUST_PROXY_HEADERS=true` только если backend находится за trusted reverse proxy;
- запущен Caddy/other TLS termination;
- `/metrics` доступен только из внутренней сети;
- backup passphrase находится в secrets manager;
- backup/restore drill выполнен перед pilot;
- `ADMIN_BOOTSTRAP_USERNAME` удалён после первоначальной настройки.

## Качество

```bash
go test ./...
go vet ./...
go build ./cmd/app
docker compose config
```
