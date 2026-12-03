# Chat routes

Все маршруты требуют:

```http
Authorization: Bearer <jwt>
```

## POST /chats/direct

Создаёт личный чат с другим пользователем или возвращает уже существующий. Повторное создание пары не создаёт дубликат: сервер использует детерминированный `direct_key` двух UUID.

### Запрос

```http
POST /chats/direct HTTP/1.1
Authorization: Bearer <jwt>
Content-Type: application/json
```

```json
{
  "user_id": "2274df87-35cc-4ca0-827e-06f214715c3d"
}
```

Пример `curl`:

```bash
curl -X POST http://localhost:8080/chats/direct \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"user_id":"2274df87-35cc-4ca0-827e-06f214715c3d"}'
```

### Ответ при создании: `201 Created`

```json
{
  "chat": {
    "id": "2b0bde61-8a49-4620-9b16-f8a04298978a",
    "type": "direct",
    "created_by": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
    "created_at": "2026-12-03T20:36:30.122837+03:00",
    "members": [
      {
        "user_id": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
        "username": "alice",
        "display_name": "Alice",
        "role": "member",
        "joined_at": "2026-12-03T20:36:30.122837+03:00",
        "last_read_seq": 0
      },
      {
        "user_id": "2274df87-35cc-4ca0-827e-06f214715c3d",
        "username": "bob",
        "display_name": "Bob",
        "role": "member",
        "joined_at": "2026-12-03T20:36:30.122837+03:00",
        "last_read_seq": 0
      }
    ]
  },
  "created": true
}
```

### Ответ, если чат уже существовал: `200 OK`

Тело ответа имеет тот же формат, но `"created": false`.

### Ошибки

- `400 Bad Request`, `invalid_user_id` — невалидный UUID или попытка создать чат с самим собой;
- `404 Not Found`, `user_not_found` — собеседник не найден.

## POST /chats/group

Создаёт групповой чат. Текущий пользователь автоматически становится `owner`. Переданные участники получают роль `member`.

### Запрос

```json
{
  "title": "General",
  "member_ids": [
    "2274df87-35cc-4ca0-827e-06f214715c3d",
    "cd9b08de-25c0-4282-b6be-2ae4a53212b8"
  ]
}
```

Пример `curl`:

```bash
curl -X POST http://localhost:8080/chats/group \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"title":"General","member_ids":["2274df87-35cc-4ca0-827e-06f214715c3d"]}'
```

### Успешный ответ: `201 Created`

```json
{
  "chat": {
    "id": "7efde31e-103e-423a-a523-8b432122eb89",
    "type": "group",
    "title": "General",
    "created_by": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
    "created_at": "2026-12-03T20:39:00+03:00",
    "members": [
      {
        "user_id": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
        "username": "alice",
        "display_name": "Alice",
        "role": "owner",
        "joined_at": "2026-12-03T20:39:00+03:00",
        "last_read_seq": 0
      },
      {
        "user_id": "2274df87-35cc-4ca0-827e-06f214715c3d",
        "username": "bob",
        "display_name": "Bob",
        "role": "member",
        "joined_at": "2026-12-03T20:39:00+03:00",
        "last_read_seq": 0
      }
    ]
  }
}
```

### Ошибки

- `400 Bad Request` — пустое/длинное название, невалидный UUID участника или слишком много участников;
- `404 Not Found` — один из участников не найден.

## GET /chats

Возвращает чаты текущего пользователя, отсортированные по времени последнего сообщения. Для чатов без сообщений используется время создания.

### Запрос

```bash
curl http://localhost:8080/chats \
  -H "Authorization: Bearer $TOKEN"
```

### Успешный ответ: `200 OK`

```json
{
  "chats": [
    {
      "id": "2b0bde61-8a49-4620-9b16-f8a04298978a",
      "type": "direct",
      "created_by": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
      "created_at": "2026-12-03T20:36:30.122837+03:00",
      "members": [
        {
          "user_id": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
          "username": "alice",
          "display_name": "Alice",
          "role": "member",
          "joined_at": "2026-12-03T20:36:30.122837+03:00",
          "last_read_seq": 4
        }
      ],
      "last_message": {
        "id": "d9e7a7d3-80d0-471b-89f1-a2810dce0aba",
        "chat_id": "2b0bde61-8a49-4620-9b16-f8a04298978a",
        "sender_id": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
        "client_message_id": "cm-4",
        "seq": 4,
        "content_type": "text",
        "payload": "sequence check 2",
        "encryption": {"algorithm": "none"},
        "key_envelopes": [],
        "receipts": [],
        "created_at": "2026-12-03T20:43:51.306499+03:00"
      },
      "unread_count": 0
    }
  ]
}
```

`unread_count` вычисляется для текущего пользователя с учётом `last_read_seq` и recipient-статусов.

## GET /chats/{chat_id}

Возвращает один чат, если текущий пользователь является его участником.

### Запрос

```bash
curl http://localhost:8080/chats/2b0bde61-8a49-4620-9b16-f8a04298978a \
  -H "Authorization: Bearer $TOKEN"
```

### Успешный ответ: `200 OK`

```json
{
  "chat": {
    "id": "2b0bde61-8a49-4620-9b16-f8a04298978a",
    "type": "direct",
    "created_by": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
    "created_at": "2026-12-03T20:36:30.122837+03:00",
    "members": []
  }
}
```

В реальном ответе `members` содержит актуальный список участников; здесь массив сокращён для краткости.

### Ошибки

- `400 Bad Request`, `invalid_chat_id` — невалидный UUID;
- `403 Forbidden`, `not_chat_member` — пользователь не является участником чата;
- `404 Not Found`, `chat_not_found` — чат не найден.
