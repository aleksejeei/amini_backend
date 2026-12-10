# WebSocket protocol v1.1

Endpoint: `GET /ws`. JWT в URL/query запрещён. Первое сообщение обязано быть `auth` в течение `WS_AUTH_TIMEOUT`.

Единый envelope всегда содержит три поля:

```json
{"type":"message","id":"client-correlation-id","payload":{}}
```

Для server-initiated events сервер генерирует `id`. В прямом ответе или `error` сервер возвращает correlation `id` входящего события.

## Client → server

- `auth`, `reauth` — `{"token":"access-token"}`;
- `message` — `{"client_msg_id":"uuid","to":"user-uuid" или "chat_id":"...","type":"text|file","data":"base64","iv":"base64-12-bytes","keys":[{"device_id":"uuid","key":"base64"}],"mentions":["user-uuid"]}`;
- `ack` — `{"message_id":"uuid"}`;
- `read` — `{"chat_id":"...","up_to_message_id":"uuid"}`;
- `get_pubkey` — `{"user_id":"uuid"}`;
- `set_pubkey` — `{"pubkey":"base64-spki"}`;
- `online_list`, `ping`.

## Server → client

- `auth_ok` — `user_id`, `device_id`, `session_id`, `last_seq`, `online_list`;
- `token_expiring` — `expires_at` Unix ms, `expires_in` seconds; client должен refresh и отправить `reauth`;
- `message_saved` — `client_msg_id`, `message_id`, `chat_id`, `seq`, `created_at`, `status`, `duplicate`;
- `message` / `message_sync` — encrypted payload с device-specific `key`;
- `status_update` — `message_id`, `chat_id`, `status`, `by`, `at`;
- `presence` — `{"user_id":"uuid","online":true|false}`; offline имеет 10-second debounce;
- `online_list` — `{"user_ids":["uuid"]}`;
- `pubkey` — `{"user_id":"uuid","devices":[{"device_id","pubkey","fingerprint"}]}`;
- `pubkey_saved`, `group_updated`, `unread_update`, `device_event`, `pong`, `error`.

Rate limit — 30 message events/minute per user across connections; превышение закрывает текущее соединение с code `4429`. Auth errors — `4401`, malformed first event — `4400`, forbidden lifecycle transition — `4403`.
