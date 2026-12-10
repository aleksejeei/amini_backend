# Auth, users и devices API

Все timestamp в JSON — Unix milliseconds UTC. Ошибки: `{"error":{"code","message","request_id","details?"}}`; каждый response содержит `X-Request-Id`.

## Регистрация и сессии

`POST /register` создаёт пользователя без auto-login:

```json
{"username":"alex","password":"N0thEncountered!","consent":{"accepted":true,"policy_version":"1.0"}}
```

`201`: `{"id","username","created_at"}`. Занятый username — `409 USERNAME_TAKEN`.

`POST /login` использует двухшаговый device lifecycle. Новое устройство передаёт только имя:

```json
{"username":"alex","password":"N0thEncountered!","device":{"name":"Chrome on Linux"}}
```

Существующее устройство: `"device":{"device_id":"uuid"}`; смешивать `device_id` и `name` нельзя. Refresh token возвращается только как HttpOnly SameSite=Strict cookie и никогда не включается в JSON.

`200`: `{"access_token","token_type":"Bearer","expires_in","device_id","user":{"id","username","created_at"}}`.

- `POST /auth/refresh` — rotation по refresh cookie; response содержит только новый access token metadata.
- `POST /logout` — `204`, отзывает текущую session.
- `POST /auth/change-password` — `{"current_password","new_password"}`, отзывает все sessions пользователя.

Нормативные ошибки: `TOKEN_MISSING`, `TOKEN_INVALID`, `TOKEN_EXPIRED`, `INVALID_CREDENTIALS`, `ACCOUNT_BLOCKED`, `REFRESH_EXPIRED`, `TOKEN_REUSED`, `RATE_LIMITED`, `VALIDATION_ERROR`.

## Users

`GET /users?q=&limit=&cursor=` — prefix search active users, `limit` 1–50. Response: `items[{id,username,online,created_at}]`, `next_cursor`.

`GET /users/{user_id}/keys` — активные device public keys пользователя:

```json
{"user_id":"uuid","devices":[{"device_id":"uuid","pubkey":"base64-spki","fingerprint":"sha256-hex"}]}
```

## Devices

- `GET /devices` — все устройства текущего пользователя, включая revoked metadata.
- `POST /devices` — регистрация/замена public key текущего устройства: `{"pubkey":"base64-spki"}` → `201 {"device_id","fingerprint"}`.
- `PATCH /devices/{device_id}` — rename: `{"name":"..."}`.
- `DELETE /devices/{device_id}` — revoke device и все его sessions.

Public key — RSA 2048/3072 SPKI в base64. Сервер фиксирует algorithm `RSA-OAEP-SHA-256` и не хранит private keys.
