# Authentication, users и devices API

Документ описывает реализованные endpoint'ы identity/session/device foundation. Формат полей — `snake_case`, время — RFC3339 UTC.

Все ответы содержат header `X-Request-Id`. Ошибки имеют формат:

```json
{
  "error": {
    "code": "VALIDATION_ERROR",
    "message": "request validation failed",
    "request_id": "request-id",
    "details": [
      {"field": "password", "reason": "must contain at least 12 characters"}
    ]
  }
}
```

## Регистрация

### `POST /register`

Создаёт пользователя, но не выполняет auto-login.

Request:

```json
{
  "username": "alex",
  "password": "N0thEncountered!",
  "consent": {
    "accepted": true,
    "policy_version": "1.0"
  }
}
```

Response `201 Created`:

```json
{
  "user": {
    "id": "uuid",
    "username": "alex",
    "status": "active",
    "role": "user",
    "consent_policy_version": "1.0",
    "consent_at": "2026-01-01T00:00:00Z",
    "created_at": "2026-01-01T00:00:00Z"
  }
}
```

Основные ошибки:

- `409 CONFLICT` — username уже занят;
- `422 VALIDATION_ERROR` — username/password/consent не прошли validation;
- `429 RATE_LIMITED` — превышено 10 регистраций/час с IP.

## Login

### `POST /login`

Проверяет credentials, создаёт или проверяет устройство и открывает session.

Для нового устройства:

```json
{
  "username": "alex",
  "password": "N0thEncountered!",
  "device": {
    "name": "Chrome on Linux",
    "public_key": "SPKI_BASE64",
    "key_algorithm": "RSA-OAEP-SHA-256"
  }
}
```

Для существующего устройства:

```json
{
  "username": "alex",
  "password": "N0thEncountered!",
  "device": {
    "device_id": "uuid"
  }
}
```

Response `200 OK`:

```json
{
  "access_token": "jwt",
  "token_type": "Bearer",
  "expires_at": "2026-01-01T00:15:00Z",
  "expires_in": 900,
  "user": {"id": "uuid", "username": "alex", "status": "active", "role": "user", "created_at": "2026-01-01T00:00:00Z"},
  "device": {
    "id": "uuid",
    "user_id": "uuid",
    "name": "Chrome on Linux",
    "public_key": "SPKI_BASE64",
    "key_algorithm": "RSA-OAEP-SHA-256",
    "key_fingerprint": "sha256-hex",
    "created_at": "2026-01-01T00:00:00Z"
  }
}
```

Refresh token не возвращается в JSON. Он устанавливается в cookie:

```text
amini_refresh=<opaque>; Path=/auth/refresh; HttpOnly; SameSite=Strict; Secure
```

`Secure` зависит от `COOKIE_SECURE`.

Основные ошибки:

- `401 AUTH_INVALID_CREDENTIALS` — одинаковый ответ для unknown username/wrong password/invalid existing device;
- `403 ACCESS_DENIED` — пользователь не active;
- `409 CONFLICT` — превышен лимит 5 активных устройств;
- `422 VALIDATION_ERROR` — некорректный device/key payload;
- `429 RATE_LIMITED` — более 5 failed attempts за 15 минут для username+IP.

## Refresh

### `POST /auth/refresh`

Тело пустое. Используется только refresh-cookie.

Response `200 OK` совпадает с login response. Старый refresh token становится недействительным, новый устанавливается в cookie.

Основные ошибки:

- `401 TOKEN_INVALID` — cookie отсутствует или token неизвестен/отозван;
- `401 TOKEN_EXPIRED` — token/session истекли;
- `401 TOKEN_REUSED` — presented token уже использован; вся session family отозвана.

## Logout

### `POST /logout`

Требует `Authorization: Bearer <access_token>`. Отзывает текущую session и очищает refresh-cookie.

Response: `204 No Content`.

## Смена пароля

### `POST /auth/change-password`

Требует access token.

```json
{
  "current_password": "N0thEncountered!",
  "new_password": "An0therStrong!"
}
```

Response: `204 No Content`.

После успешной смены пароля все sessions пользователя отзываются, включая текущую. Клиент должен выполнить login заново.

## Текущий пользователь

### `GET /users/me`

Требует access token. Возвращает пользователя текущей session.

## Поиск пользователей

### `GET /users?q=al&limit=50&cursor=...`

Требует access token. Выполняет prefix search по normalized username.

Response:

```json
{
  "items": [
    {"id": "uuid", "username": "alex", "created_at": "2026-01-01T00:00:00Z"}
  ],
  "next_cursor": "opaque-cursor"
}
```

`limit`: 1–100, default 50. Полнотекстового поиска нет.

## Ключи пользователя

### `GET /users/{user_id}/keys`

Требует access token. Возвращает только активные неотозванные устройства пользователя:

```json
{
  "items": [
    {
      "device_id": "uuid",
      "public_key": "SPKI_BASE64",
      "key_algorithm": "RSA-OAEP-SHA-256",
      "fingerprint": "sha256-hex"
    }
  ]
}
```

## Устройства

### `GET /devices`

Возвращает устройства текущего пользователя. Поле `current=true` у устройства текущей session.

### `POST /devices`

Заменяет public key устройства, привязанного к текущей session. Endpoint не создаёт дополнительное устройство: новые устройства создаются через `/login`.

```json
{
  "name": "Chrome on Linux",
  "public_key": "NEW_SPKI_BASE64",
  "key_algorithm": "RSA-OAEP-SHA-256"
}
```

Response `200 OK` содержит обновлённое устройство.

### `DELETE /devices/{device_id}`

Отзывает устройство текущего пользователя и все sessions этого устройства.

Response: `204 No Content`.

## Health

### `GET /healthz`

Проверяет, что процесс запущен.

### `GET /readyz`

Проверяет доступность PostgreSQL. При недоступности возвращает `503 SERVICE_UNAVAILABLE`.
