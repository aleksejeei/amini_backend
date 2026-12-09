# Chat routes

Все routes требуют `Authorization: Bearer <access_token>` и используют общий error contract с `X-Request-Id`.

## `POST /chats`

Создаёт direct или group chat.

Direct chat детерминирован парой пользователей: повторный запрос возвращает уже существующий chat без дубликата.

```json
{
  "type": "direct",
  "user_id": "target-user-uuid"
}
```

Group chat:

```json
{
  "type": "group",
  "name": "Team",
  "member_ids": ["user-uuid"]
}
```

Создатель группы становится `owner`. Лимит — 50 активных участников.

Response `201 Created`:

```json
{
  "chat": {
    "id": "chat-uuid",
    "type": "group",
    "title": "Team",
    "created_by": "user-uuid",
    "created_at": "2026-01-01T00:00:00Z",
    "members": ["owner-uuid", "user-uuid"]
  }
}
```

## `GET /chats`

Возвращает активные чаты текущего пользователя:

```json
{"items": [{"id": "chat-uuid", "type": "direct", "created_by": "user-uuid", "created_at": "2026-01-01T00:00:00Z"}]}
```

## `GET /chats/{chat_id}`

Возвращает chat вместе со списком активных участников. Для неучастника возвращается `404 RESOURCE_NOT_FOUND`.

## Membership management

### `POST /chats/{chat_id}/members`

Добавляет участника в group chat:

```json
{"user_id": "user-uuid", "role": "member"}
```

`role` может быть `member` или `admin`; default — `member`.

### `DELETE /chats/{chat_id}/members/{user_id}`

Исключает участника из group chat.

### `PATCH /chats/{chat_id}/members/{user_id}`

Изменяет роль участника:

```json
{"role": "admin"}
```

## Правила доступа

- управлять составом могут только `owner` и `admin`;
- изменять роли может только `owner`;
- нельзя изменить/исключить owner без прав owner;
- admin не может исключить или изменить owner;
- новый или повторно добавленный участник видит историю только от `visible_from_seq`;
- исключённый участник не проходит membership authorization и не получает новые события чата;
- изменения генерируют realtime/durable `group_updated` и записываются в audit log.

## Ошибки

- `403 ACCESS_DENIED` — роль участника не разрешает операцию;
- `404 RESOURCE_NOT_FOUND` — chat/user не найден или пользователь не является активным участником;
- `422 VALIDATION_ERROR` — неверный UUID, роль, тип чата или превышен лимит участников.
