# Chat routes

Текущая реализация покрывает direct chats. Group chats и membership management реализуются на следующем этапе.

Все routes требуют `Authorization: Bearer <access_token>` и используют общий error contract с `X-Request-Id`.

## `POST /chats`

Создаёт direct chat или возвращает уже существующий детерминированный chat для пары пользователей.

```json
{
  "type": "direct",
  "user_id": "target-user-uuid"
}
```

Response `201 Created`:

```json
{
  "chat": {
    "id": "chat-uuid",
    "type": "direct",
    "created_by": "user-uuid",
    "created_at": "2026-01-01T00:00:00Z",
    "members": ["user-uuid", "target-user-uuid"]
  }
}
```

`type=group` пока возвращает `422 VALIDATION_ERROR`.

## `GET /chats`

Возвращает активные чаты текущего пользователя:

```json
{"items": [{"id": "chat-uuid", "type": "direct", "created_by": "user-uuid", "created_at": "2026-01-01T00:00:00Z"}]}
```

## `GET /chats/{chat_id}`

Возвращает chat вместе со списком активных участников. Для неучастника возвращается `404 RESOURCE_NOT_FOUND`.

## Group chats этапа 3

`POST /chats` также принимает:

```json
{"type":"group","name":"Team","member_ids":["user-uuid"]}
```

Создатель становится `owner`. Лимит — 50 участников.

Membership management:

- `POST /chats/{chat_id}/members` — добавить участника, body `{"user_id":"uuid","role":"member|admin"}`;
- `DELETE /chats/{chat_id}/members/{user_id}` — исключить участника;
- `PATCH /chats/{chat_id}/members/{user_id}` — изменить роль, body `{"role":"member|admin"}`.

Новый или повторно добавленный участник видит историю только от текущего `chat_seq`. Исключённый участник не проходит membership authorization. Изменения генерируют realtime/durable `group_updated`.
