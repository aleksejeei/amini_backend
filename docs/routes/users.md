# User routes

Все маршруты в этом документе требуют заголовок:

```http
Authorization: Bearer <jwt>
```

## GET /users

Возвращает список пользователей. По умолчанию текущий пользователь исключается из списка.

### Query-параметры

| Параметр | По умолчанию | Назначение |
|---|---:|---|
| `include_self` | `false` | Если `true`, включить текущего пользователя в список. |

### Запрос

```bash
curl http://localhost:8080/users \
  -H "Authorization: Bearer $TOKEN"
```

### Успешный ответ: `200 OK`

```json
{
  "users": [
    {
      "id": "2274df87-35cc-4ca0-827e-06f214715c3d",
      "username": "bob",
      "display_name": "Bob",
      "public_key": "-----BEGIN PUBLIC KEY-----\n...\n-----END PUBLIC KEY-----",
      "public_key_updated_at": "2026-12-03T20:40:00+03:00",
      "created_at": "2026-12-03T20:36:30.112837+03:00",
      "online": true
    }
  ]
}
```

`online` отражает наличие хотя бы одного активного WebSocket-подключения у пользователя.

### Ошибка без токена: `401 Unauthorized`

```json
{
  "error": {
    "code": "missing_token",
    "message": "Authorization Bearer token is required"
  }
}
```

## GET /users/me

Возвращает текущего пользователя.

### Запрос

```bash
curl http://localhost:8080/users/me \
  -H "Authorization: Bearer $TOKEN"
```

### Успешный ответ: `200 OK`

```json
{
  "user": {
    "id": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
    "username": "alice",
    "display_name": "Alice",
    "created_at": "2026-12-03T20:36:30.095373+03:00",
    "online": false
  }
}
```

## PUT /users/me/public-key

Сохраняет публичный ключ текущего пользователя. Приватный ключ на сервер передавать нельзя.

### Запрос

```http
PUT /users/me/public-key HTTP/1.1
Authorization: Bearer <jwt>
Content-Type: application/json
```

```json
{
  "public_key": "-----BEGIN PUBLIC KEY-----\n...\n-----END PUBLIC KEY-----"
}
```

Пример `curl`:

```bash
curl -X PUT http://localhost:8080/users/me/public-key \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"public_key":"-----BEGIN PUBLIC KEY-----\n...\n-----END PUBLIC KEY-----"}'
```

### Успешный ответ: `200 OK`

```json
{
  "user": {
    "id": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
    "username": "alice",
    "display_name": "Alice",
    "public_key": "-----BEGIN PUBLIC KEY-----\n...\n-----END PUBLIC KEY-----",
    "public_key_updated_at": "2026-12-03T20:40:00+03:00",
    "created_at": "2026-12-03T20:36:30.095373+03:00",
    "online": false
  }
}
```

### Ошибки

- `400 Bad Request`, `invalid_public_key` — пустой или слишком длинный ключ;
- `401 Unauthorized` — отсутствует или недействителен JWT.

## GET /users/{user_id}/public-key

Возвращает публичный ключ пользователя по UUID. Если ключ ещё не установлен, `public_key` будет `null`.

### Запрос

```bash
curl http://localhost:8080/users/28115f8c-9a37-4b61-8c5b-6703eb4bd1af/public-key \
  -H "Authorization: Bearer $TOKEN"
```

### Успешный ответ: `200 OK`

```json
{
  "user_id": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
  "public_key": "-----BEGIN PUBLIC KEY-----\n...\n-----END PUBLIC KEY-----"
}
```

### Ошибки

- `400 Bad Request`, `invalid_user_id` — `user_id` не является UUID;
- `404 Not Found`, `user_not_found` — пользователь не найден;
- `401 Unauthorized` — отсутствует или недействителен JWT.
