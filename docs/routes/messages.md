# Message routes

Message API реализован для end-to-end encrypted direct и group messages. Plaintext не принимается.

## `POST /chats/{chat_id}/messages`

Создаёт encrypted message. Также допускается `to` вместо `chat_id` для автоматического создания direct chat.

```json
{
  "client_msg_id": "uuid",
  "type": "text",
  "ciphertext": "BASE64_AES_GCM_CIPHERTEXT",
  "iv": "BASE64_12_BYTES",
  "keys": [
    {
      "device_id": "device-uuid",
      "wrapped_key": "BASE64_RSA_OAEP_WRAPPED_KEY",
      "algorithm": "RSA-OAEP-SHA-256"
    }
  ],
  "mentions": []
}
```

Response `202 Accepted`:

```json
{
  "message_id": "uuid",
  "chat_id": "uuid",
  "chat_seq": 42,
  "status": "sent",
  "duplicate": false,
  "received_at": "2026-01-01T00:00:00Z"
}
```

Правила:

- `client_msg_id` обязателен и должен быть UUID;
- `(sender_device_id, client_msg_id)` идемпотентен; повтор с тем же содержимым не создаёт дубликат;
- `iv` после base64 decode обязан быть 96 бит;
- `keys` должны точно совпадать с активными устройствами всех активных участников, иначе `422 KEY_MISMATCH`;
- encrypted envelope ограничен 16 KiB;
- в MVP поддерживается только `type=text`.

## `GET /history?chat_id=<uuid>&limit=50&cursor=...`

Вместо `chat_id` можно передать `to=<user_id>` для существующего direct chat; GET не создаёт новый чат.

Возвращает историю чата в хронологическом порядке. Поддерживаются metadata filters:

- `sender_id`;
- `from` / `until` в RFC3339;
- `type`.

Для текущего устройства возвращается только его wrapped key. Если envelope для устройства отсутствует, сообщение возвращается как metadata placeholder с `available=false` и без `ciphertext`, `iv`, `key`.

```json
{
  "items": [
    {
      "id": "uuid",
      "chat_id": "uuid",
      "sender_id": "uuid",
      "sender_device_id": "uuid",
      "client_msg_id": "uuid",
      "chat_seq": 42,
      "type": "text",
      "ciphertext": "BASE64",
      "iv": "BASE64",
      "key": {"device_id": "uuid", "wrapped_key": "BASE64", "algorithm": "RSA-OAEP-SHA-256"},
      "mentions": [],
      "created_at": "2026-01-01T00:00:00Z",
      "available": true,
      "status": "delivered"
    }
  ],
  "next_cursor": "opaque-cursor"
}
```

## Sync, unread и privacy

`GET /sync?since_seq=N&limit=200` возвращает durable per-device events в порядке `sync_seq`. В поток записываются message/message_sync/status/group/device/unread/notification events.

После нового сообщения устройства получателя также получают:

- `unread_update` с агрегированным `unread_count`;
- neutral `notification` только с metadata (`chat_id`, `message_id`, `sender_id`, `priority`) и без plaintext/ciphertext/keys.

`GET /me/export` возвращает machine-readable JSON пользователя, устройств, чатов и отправленных encrypted messages; операция журналируется. `DELETE /me` немедленно обезличивает/блокирует пользователя, очищает password hash, отзывает devices/sessions, очищает refresh-cookie и создаёт deletion request с purge через 30 дней.
