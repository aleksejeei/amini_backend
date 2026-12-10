# History и sync

Отправка сообщений выполняется через WebSocket; REST endpoint создания сообщений отсутствует намеренно.

## `GET /history`

Query:

- `chat_id` или `to` (для deterministic direct chat);
- `before` — Unix ms или opaque `next_cursor`;
- `limit` 1–200, default 50;
- optional metadata filters: `sender_id`, `type=text|file`, `from`, `until` в Unix ms.

Response:

```json
{"items":[{"id":"uuid","chat_id":"...","sender_id":"uuid","client_msg_id":"uuid","seq":123,"type":"text","data":"base64","iv":"base64","key":"base64","mentions":[],"created_at":1735689600000,"available":true,"status":"sent"}],"next_cursor":"opaque"}
```

Messages внутри страницы идут chronologically ascending. Для current device возвращается только его device-specific `key`. Если envelope недоступен, возвращается metadata placeholder `available=false` без `data`, `iv`, `key`.

## `GET /sync?since_seq=0&limit=200`

Возвращает durable per-device outbox events, ordered by global sequence:

```json
{"events":[{"seq":10,"type":"message","payload":{}}],"last_seq":10,"has_more":false}
```

`seq` глобально монотонен, но у конкретного устройства может быть разреженным, потому что sequence разделяется всеми сущностями. Клиент сохраняет `last_seq` и использует его как следующий `since_seq`.
