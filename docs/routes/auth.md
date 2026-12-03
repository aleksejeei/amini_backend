# Auth routes

Маршруты регистрации и входа публичные. Остальные API требуют `Authorization: Bearer <token>`.

## POST /register

Создаёт пользователя. Пароль сохраняется только в виде bcrypt-хеша.

### Правила входных данных

- `username` — обязательное поле, 3–32 символа: латинские буквы, цифры, `_`, `.`, `-`;
- `password` — обязательное поле, минимум 8 символов и максимум 72 байта (ограничение bcrypt; Unicode-символ может занимать несколько байт);
- `display_name` — необязательное поле, до 128 символов; если не передано, используется `username`.

### Запрос

```http
POST /register HTTP/1.1
Content-Type: application/json
```

```json
{
  "username": "alice",
  "password": "password123",
  "display_name": "Alice"
}
```

Пример `curl`:

```bash
curl -X POST http://localhost:8080/register \
  -H 'Content-Type: application/json' \
  -d '{"username":"alice","password":"password123","display_name":"Alice"}'
```

### Успешный ответ: `201 Created`

```json
{
  "user": {
    "id": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
    "username": "alice",
    "display_name": "Alice",
    "created_at": "2026-12-03T20:36:30.095373+03:00"
  },
  "token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...",
  "token_type": "Bearer",
  "expires_at": "2026-12-06T20:36:30.123456789Z"
}
```

### Ошибки

`400 Bad Request` — невалидный JSON, username или password:

```json
{
  "error": {
    "code": "invalid_password",
    "message": "password must contain at least 8 characters"
  }
}
```

`409 Conflict` — username уже занят, включая совпадение в другом регистре:

```json
{
  "error": {
    "code": "username_taken",
    "message": "username is already registered"
  }
}
```

## POST /login

Проверяет учётные данные и возвращает JWT. Срок действия по умолчанию — 72 часа.

### Запрос

```http
POST /login HTTP/1.1
Content-Type: application/json
```

```json
{
  "username": "alice",
  "password": "password123"
}
```

Пример `curl`:

```bash
curl -X POST http://localhost:8080/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"alice","password":"password123"}'
```

### Успешный ответ: `200 OK`

```json
{
  "user": {
    "id": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
    "username": "alice",
    "display_name": "Alice",
    "created_at": "2026-12-03T20:36:30.095373+03:00"
  },
  "token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...",
  "token_type": "Bearer",
  "expires_at": "2026-12-06T20:36:30.123456789Z"
}
```

### Ошибки

`404 Not Found` — пользователь не найден:

```json
{
  "error": {
    "code": "user_not_found",
    "message": "user was not found"
  }
}
```

`401 Unauthorized` — неверный пароль:

```json
{
  "error": {
    "code": "invalid_password",
    "message": "password is incorrect"
  }
}
```

## Использование JWT

Для REST API токен передаётся в заголовке:

```http
Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...
```

Для WebSocket предпочтительный вариант в браузере сейчас:

```text
/ws?token=<jwt>
```

Заголовок `Authorization` также поддерживается при WebSocket-подключении для небраузерных клиентов.
