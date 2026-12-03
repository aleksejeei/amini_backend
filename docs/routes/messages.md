# Message routes

REST API используется для чтения истории и incremental-синхронизации. Отправка сообщений в прототипе выполняется через WebSocket-событие `message`, описанное в [../websocket.md](../websocket.md).

Все маршруты требуют:

```http
Authorization: Bearer <jwt>
```

## Модель сообщения в ответах

```json
{
  "id": "9d0389b2-56cc-42d0-abfb-f12638f19a83",
  "chat_id": "2b0bde61-8a49-4620-9b16-f8a04298978a",
  "sender_id": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
  "client_message_id": "cm-1",
  "seq": 1,
  "content_type": "text",
  "payload": "hello bob",
  "encryption": {
    "algorithm": "none"
  },
  "key_envelopes": [],
  "receipts": [
    {
      "message_id": "9d0389b2-56cc-42d0-abfb-f12638f19a83",
      "user_id": "2274df87-35cc-4ca0-827e-06f214715c3d",
      "status": "read",
      "delivered_at": "2026-12-03T20:37:19.886188+03:00",
      "read_at": "2026-12-03T20:37:19.891404+03:00",
      "updated_at": "2026-12-03T20:37:19.891404+03:00"
    }
  ],
  "created_at": "2026-12-03T20:37:19.880484+03:00"
}
```

Поля:

- `seq` — монотонная последовательность внутри чата;
- `payload` — opaque-содержимое; сейчас plaintext, позже может быть ciphertext/base64;
- `encryption` — метаданные шифрования;
- `key_envelopes` — зашифрованные ключи для участников, зарезервировано для E2E;
- `receipts` — статусы каждого получателя; строки отправителя здесь нет.

## GET /chats/{chat_id}/messages

Возвращает окно истории в хронологическом порядке.

### Query-параметры

| Параметр | По умолчанию | Ограничения | Назначение |
|---|---:|---|---|
| `limit` | `50` | `1..200` | Размер окна. |
| `before_seq` | `0` | неотрицательное число | Если больше 0, вернуть сообщения с `seq < before_seq`. Если 0 — последние сообщения чата. |

### Запрос

```bash
curl 'http://localhost:8080/chats/2b0bde61-8a49-4620-9b16-f8a04298978a/messages?limit=50' \
  -H "Authorization: Bearer $TOKEN"
```

### Успешный ответ: `200 OK`

```json
{
  "before_seq": 0,
  "chat_id": "2b0bde61-8a49-4620-9b16-f8a04298978a",
  "has_more": false,
  "limit": 50,
  "messages": [
    {
      "id": "9d0389b2-56cc-42d0-abfb-f12638f19a83",
      "chat_id": "2b0bde61-8a49-4620-9b16-f8a04298978a",
      "sender_id": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
      "client_message_id": "cm-1",
      "seq": 1,
      "content_type": "text",
      "payload": "hello bob",
      "encryption": {"algorithm": "none"},
      "key_envelopes": [],
      "receipts": [],
      "created_at": "2026-12-03T20:37:19.880484+03:00"
    }
  ]
}
```

Для загрузки предыдущего окна возьмите минимальный `seq` из ответа и выполните запрос с `before_seq=<минимальный seq>`.

### Ошибки

- `400 Bad Request` — невалидный UUID, `limit` или `before_seq`;
- `403 Forbidden`, `not_chat_member` — пользователь не участник чата;
- `404 Not Found`, `chat_not_found` — чат не найден.

## GET /chats/{chat_id}/sync

Возвращает сообщения с `seq > after_seq`. Используется после переподключения клиента.

### Query-параметры

| Параметр | По умолчанию | Ограничения | Назначение |
|---|---:|---|---|
| `after_seq` | `0` | неотрицательное число | Последний уже обработанный клиентом `seq`. Для полной загрузки используйте `0`. |
| `limit` | `100` | `1..500` | Максимальное количество сообщений в ответе. |

### Запрос

```bash
curl 'http://localhost:8080/chats/2b0bde61-8a49-4620-9b16-f8a04298978a/sync?after_seq=10&limit=100' \
  -H "Authorization: Bearer $TOKEN"
```

### Успешный ответ: `200 OK`

```json
{
  "chat_id": "2b0bde61-8a49-4620-9b16-f8a04298978a",
  "after_seq": 10,
  "latest_seq": 12,
  "has_more": false,
  "messages": [
    {
      "id": "uuid-message-11",
      "chat_id": "2b0bde61-8a49-4620-9b16-f8a04298978a",
      "sender_id": "uuid-sender",
      "client_message_id": "cm-11",
      "seq": 11,
      "content_type": "text",
      "payload": "new message",
      "encryption": {"algorithm": "none"},
      "key_envelopes": [],
      "receipts": [],
      "created_at": "2026-12-03T21:00:00+03:00"
    }
  ]
}
```

Если `has_more=true`, клиент должен повторить sync с `after_seq` равным `seq` последнего полученного сообщения.

## GET /history?to={user_id}

Compatibility-маршрут из предварительного ТЗ для личной переписки. Не создаёт direct-чат автоматически: сначала вызовите `POST /chats/direct`. Если чата ещё нет, вернётся `chat: null` и пустой массив сообщений.

### Query-параметры

| Параметр | Обязательность | Назначение |
|---|---|---|
| `to` | обязательный | UUID собеседника. |
| `limit` | необязательный, по умолчанию `50` | Размер окна, `1..200`. |
| `before_seq` | необязательный, по умолчанию `0` | Верхняя граница истории. |

### Запрос

```bash
curl 'http://localhost:8080/history?to=2274df87-35cc-4ca0-827e-06f214715c3d&limit=50' \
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
  },
  "messages": [],
  "before_seq": 0,
  "limit": 50,
  "has_more": false
}
```

В реальном ответе `members` и `messages` заполнены актуальными данными; здесь они сокращены для краткости.

### Ошибки

- `400 Bad Request`, `invalid_user_id` — параметр `to` отсутствует или не является UUID;
- `401 Unauthorized` — отсутствует или недействителен JWT.
