# Запуск backend v1.1

## Локально

```bash
cp .env.example .env
# поднять PostgreSQL и создать чистую БД; старые volumes несовместимы
go run ./cmd/app
```

Health checks: `GET /healthz`, `GET /readyz`.

## Docker Compose

```bash
docker compose up --build -d postgres app
```

Compose создаёт отдельный volume `amini-files` для encrypted file blobs и публикует backend на `127.0.0.1:${HTTP_PORT:-8000}`. TLS termination выполняется внешним reverse proxy. При обновлении со старой версии volume PostgreSQL нужно пересоздать вручную после backup/restore решения; automatic destructive migration отсутствует намеренно.

## Ключевые env

- `ACCESS_TTL` default `15m`, maximum `15m`;
- `REFRESH_TTL` default `336h` (14 дней);
- `SESSION_ABSOLUTE_TTL` default `720h` (30 дней);
- `RETENTION_DAYS` default 365 для сообщений;
- `FILE_RETENTION` default `720h`;
- `FILE_STORAGE_DIR`, `FILE_MAX_BYTES`, `FILE_ALLOWED_TYPES`;
- `PUSH_ENABLED`, `VAPID_PUBLIC_KEY`, `VAPID_PRIVATE_KEY`, `VAPID_SUBJECT`;
- `KEY_BACKUP_MAX_BYTES`.

Smoke после запуска:

```bash
BASE_URL=http://localhost:8000 ./scripts/smoke.sh
```

Основной контроль качества: `go test ./...`, `go vet ./...`, `go build ./cmd/app`.
