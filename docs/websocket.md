# WebSocket API

Endpoint: `GET /ws`.

JWT запрещено передавать в URL/query. Если `?token=` присутствует, сервер отклоняет handshake. Проверка `Origin` выполняется по server allowlist.

## Authentication

Первое событие после upgrade должно быть отправлено в течение `WS_AUTH_TIMEOUT` (по умолчанию 5 секунд):

```json
{"type": "auth", "token": "ACCESS_TOKEN"}
```

Успешный ответ:

```json
{
  "type": "auth_ok",
  "payload": {
    "user_id": "uuid",
    "device_id": "uuid",
    "session_id": "uuid",
    "last_sync_seq": 0,
    "online": ["user-uuid"]
  }
}
```

До `auth_ok` остальные события не принимаются. Недействительный token закрывает соединение кодом `4401`, malformed first event — `4400`.

За 60 секунд до истечения access token сервер отправляет `token_expiring`. После REST refresh клиент отправляет:

```json
{"type": "reauth", "token": "NEW_ACCESS_TOKEN"}
```

## Отправка сообщения

```json
{
  "type": "message",
  "payload": {
    "chat_id": "uuid",
    "client_msg_id": "uuid",
    "type": "text",
    "ciphertext": "BASE64",
    "iv": "BASE64_12_BYTES",
    "keys": [{"device_id": "uuid", "wrapped_key": "BASE64", "algorithm": "RSA-OAEP-SHA-256"}],
    "mentions": []
  }
}
```

После сохранения текущее устройство отправителя получает `message_saved`. Остальные устройства отправителя получают `message_sync`, устройства получателя — `message`. Каждое realtime-сообщение содержит только wrapped key целевого устройства.

## Доставка и прочтение

Получатель подтверждает доставку:

```json
{"type": "ack", "payload": {"message_id": "uuid"}}
```

Read-up-to:

```json
{"type": "read", "payload": {"chat_id": "uuid", "up_to_seq": 42}}
```

Отправителю приходит `status_update` с `delivered` или `read`.

## Presence

После подключения сервер рассылает `presence` events. Offline event задерживается на 10 секунд против мерцания. Текущий список можно запросить событием `online_list`.

## Errors

Ошибки после auth возвращаются как sanitized events без SQL/internal details:

```json
{"type": "error", "payload": {"code": "MESSAGE_REJECTED", "message": "..."}}
```
