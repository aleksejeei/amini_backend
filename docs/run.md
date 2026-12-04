# Запуск и конфигурация backend Amini

## Требования

Для полного локального запуска в контейнерах достаточно Docker и Docker Compose. Go и PostgreSQL на хосте нужны только для варианта разработки без контейнеризации backend.

## Быстрый старт в Docker

1. Соберите образ backend и запустите backend вместе с PostgreSQL:

   ```bash
   docker compose up --build -d
   ```

2. Проверьте состояние контейнеров:

   ```bash
   docker compose ps
   ```

3. Проверьте состояние сервиса:

   ```bash
   curl http://localhost:8080/health
   ```

   Ожидаемый ответ:

   ```json
   {"status":"ok"}
   ```

Backend опубликован на `127.0.0.1:8080`, PostgreSQL — на `127.0.0.1:5433` для доступа с хоста. Внутри compose-сети backend подключается к PostgreSQL по адресу `postgres:5432`. Миграции применяются автоматически при старте backend.

Полезные команды:

```bash
docker compose logs -f app       # логи backend
docker compose logs -f postgres  # логи PostgreSQL
docker compose restart app       # перезапуск backend
docker compose up --build -d     # пересборка и обновление backend
docker compose down              # остановка окружения
```

Данные PostgreSQL сохраняются в named volume `amini-postgres-data` и не удаляются при обычном `docker compose down`.

Порты и основные параметры можно переопределить переменными окружения Docker Compose:

```bash
HTTP_PORT=18080 POSTGRES_PORT=15433 docker compose up --build -d
```

Поддерживаются `HTTP_PORT`, `POSTGRES_PORT`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB`, `APP_ENV`, `JWT_SECRET`, `JWT_TTL`, `ALLOWED_ORIGINS` и `WS_MAX_MESSAGE_BYTES`. Значения по умолчанию предназначены только для локальной разработки.

## Запуск backend на хосте для разработки

1. Скопируйте пример конфигурации:

   ```bash
   cp .env.example .env
   ```

2. Запустите только PostgreSQL:

   ```bash
   docker compose up -d postgres
   ```

3. Запустите backend:

   ```bash
   go run ./cmd/app
   ```

   или:

   ```bash
   make run
   ```

4. Проверьте состояние сервиса:

   ```bash
   curl http://localhost:8080/health
   ```

Миграции применяются автоматически при старте сервера.

## Конфигурация

Конфигурация читается из переменных окружения. Если в текущей директории есть `.env`, он загружается автоматически; уже установленные переменные окружения имеют приоритет.

| Переменная | Значение по умолчанию | Назначение |
|---|---:|---|
| `APP_ENV` | `development` | Окружение: `development` или `production`. |
| `HTTP_ADDR` | `:8080` | Адрес и порт HTTP/WebSocket сервера. |
| `DATABASE_URL` | `postgres://amini:amini@localhost:5433/amini?sslmode=disable` | Строка подключения PostgreSQL. |
| `JWT_SECRET` | `dev-only-secret-change-me` | Секрет подписи JWT. В `production` должен быть уникальным и содержать минимум 32 байта. |
| `JWT_TTL` | `72h` | Срок действия JWT. Формат `time.Duration` Go, например `24h`, `72h`, `30m`. |
| `ALLOWED_ORIGINS` | пусто | Список разрешённых Origin через запятую для CORS и WebSocket. Пустое значение разрешает все Origin только вне `production`. |
| `WS_ALLOWED_ORIGINS` | пусто | Устаревшее имя `ALLOWED_ORIGINS`; поддерживается для совместимости. |
| `WS_MAX_MESSAGE_BYTES` | `65536` | Максимальный размер одного WebSocket-фрейма/сообщения в байтах. |

Пример `.env` находится в `.env.example`.

## Полезные команды

```bash
make docker-up   # собрать и запустить backend + PostgreSQL
make docker-down # остановить docker-compose окружение
make docker-logs # смотреть логи backend
make db-up       # запустить только PostgreSQL в Docker
make run         # запустить backend на хосте
make build       # собрать bin/amini-server
go test ./...    # проверить компиляцию пакетов; функциональные тесты пока не добавлены
go vet ./...     # статический анализ
```

## Остановка

Сервер корректно завершает работу по `SIGINT`/`SIGTERM` (`Ctrl+C`). HTTP-сервер останавливается gracefully, активные WebSocket-соединения закрываются.

## Примечания для production

Текущий репозиторий является backend-прототипом. Перед production-эксплуатацией необходимо как минимум:

- задать уникальный случайный `JWT_SECRET` длиной минимум 32 байта и хранить его в секрет-хранилище;
- включить HTTPS/WSS;
- явно ограничить `ALLOWED_ORIGINS` доверенными доменами;
- добавить rate limiting и более строгую валидацию;
- использовать отдельного пользователя PostgreSQL с минимально необходимыми правами;
- настроить централизованные логи, метрики и резервное копирование;
- провести отдельное проектирование и ревью криптографического протокола перед включением E2E-шифрования.
