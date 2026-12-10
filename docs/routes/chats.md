# Groups, chats, files, push и key backup routes

Все routes требуют Bearer token; время — Unix ms.

## Groups

- `POST /groups` — `{"name":"Team","member_ids":["uuid"]}` → `201 {"chat_id"}`; creator становится `owner`, лимит 50 участников.
- `GET /groups` — список group chats текущего пользователя.
- `GET /groups/{chat_id}` — group с active members.
- `POST /groups/{chat_id}/members` — `{"user_id":"uuid","role":"member|admin"}`.
- `DELETE /groups/{chat_id}/members/{user_id}` — исключить участника.
- `PATCH /groups/{chat_id}/members/{user_id}` — `{"role":"member|admin"}`.

Direct chats не создаются отдельным POST: они лениво создаются первым WebSocket message с `to`. Direct chat id — SHA-256 hex от lexicographically sorted user UUIDs через `:`.

`GET /chats` — supplementary list всех активных чатов с `unread_count` и `notifications_muted`.
`PATCH /chats/{chat_id}/notifications` — `{"muted":true|false}`; mention override обрабатывается notification logic.

## Files

`POST /files` — multipart encrypted blob:

- fields: `chat_id`, `declared_type`, `file`;
- максимум 25 MiB по умолчанию (`FILE_MAX_BYTES`);
- requester должен быть active chat member;
- response `201 {"file_id","size"}`.

`GET /files/{file_id}` — stream `application/octet-stream` только active chat member. Сервер не видит plaintext и не логирует blob/path.

## Web Push

`POST /push/subscribe`:

```json
{"endpoint":"https://push-service/...","keys":{"p256dh":"base64url","auth":"base64url"}}
```

Выполняет upsert subscription текущего device → `201 {"subscribed":true}`. `DELETE /push/subscribe` удаляет subscription текущего device. Endpoint является secret-bearing URL и не пишется в logs/audit.

## Encrypted key backup

- `PUT /devices/{device_id}/key-backup` — `{"encrypted_blob":"base64"}`, replace/create;
- `GET /me/key-backups` — `items[{device_id,encrypted_blob,created_at,updated_at}]`;
- `DELETE /devices/{device_id}/key-backup` — удалить.

Сервер хранит только opaque encrypted blob, не расшифровывает и не логирует его.
