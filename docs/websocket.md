# WebSocket API

WebSocket используется для realtime-работы чатов: отправки сообщений, получения новых сообщений, presence, статусов доставки/прочтения, синхронизации и обмена публичными ключами.

## Подключение

```text
GET /ws?token=<jwt>
```

Пример в браузере:

```js
const ws = new WebSocket(
  `ws://localhost:8080/ws?token=${encodeURIComponent(token)}`
);
```

Для production необходимо использовать `wss://`.

Также поддерживается передача токена в заголовке `Authorization: Bearer <jwt>` для небраузерных клиентов. Если переданы оба варианта, используется query-параметр.

Важно: JWT в query-параметре может попадать в access-логи reverse proxy, балансировщиков и систем мониторинга. Там, где клиент позволяет, предпочтительнее заголовок `Authorization`; для браузерного WebSocket обязательно используйте `wss://` и ограничьте время жизни токена.

При успешном подключении сервер отправляет `online_list`. Другие online-пользователи получают `presence`.

## Общий формат envelope

Все сообщения — JSON-документы.

### От клиента к серверу

```json
{
  "type": "message",
  "request_id": "optional-client-request-id",
  "data": {}
}
```

- `type` — обязательное имя события;
- `request_id` — необязательный идентификатор запроса; сервер копирует его в прямой ответ (`message_saved`, `sync_result`, `pubkey`, `pong` или `error`);
- `data` — объект данных события.

### От сервера к клиенту

```json
{
  "type": "message",
  "request_id": "optional-client-request-id",
  "data": {}
}
```

## События клиента

| `type` | Назначение |
|---|---|
| `ping` | Проверка соединения на прикладном уровне. |
| `message` | Отправка сообщения в чат. |
| `sync_chat` | Incremental-синхронизация сообщений чата. |
| `message_status` | Отметка `delivered` или `read`. |
| `set_pubkey` | Сохранение публичного ключа текущего пользователя. |
| `get_pubkey` | Запрос публичного ключа пользователя. |

## События сервера

| `type` | Назначение |
|---|---|
| `pong` | Ответ на `ping`. |
| `online_list` | Список UUID пользователей в сети сразу после подключения. |
| `presence` | Пользователь стал online или offline. |
| `chat` | Для пользователя создан новый чат. |
| `message` | Новое сообщение в чате. |
| `message_saved` | Подтверждение сохранения отправленного сообщения. |
| `status_update` | Изменение recipient-статуса сообщения. |
| `sync_result` | Результат `sync_chat`. |
| `pubkey` | Публичный ключ пользователя или уведомление о его обновлении. |
| `error` | Ошибка обработки события. |

## ping/pong

Запрос:

```json
{
  "type": "ping",
  "request_id": "ping-1",
  "data": {}
}
```

Ответ:

```json
{
  "type": "pong",
  "request_id": "ping-1"
}
```

Сервер также использует WebSocket ping/pong control frames для обнаружения разрыва соединения.

## online_list

Отправляется сразу после регистрации подключения.

```json
{
  "type": "online_list",
  "data": {
    "user_ids": [
      "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
      "2274df87-35cc-4ca0-827e-06f214715c3d"
    ]
  }
}
```

Список содержит UUID пользователей, у которых есть хотя бы одно активное подключение. Текущий пользователь также включён.

## presence

Рассылается при первом подключении пользователя и после закрытия его последнего подключения.

```json
{
  "type": "presence",
  "data": {
    "user_id": "2274df87-35cc-4ca0-827e-06f214715c3d",
    "online": true,
    "at": "2026-12-03T17:37:02.478775537Z"
  }
}
```

## Уведомление о новом чате: `chat`

Когда пользователь через REST создаёт direct- или group-чат, всем активным подключениям участников отправляется событие:

```json
{
  "type": "chat",
  "data": {
    "chat": {
      "id": "2b0bde61-8a49-4620-9b16-f8a04298978a",
      "type": "direct",
      "created_by": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
      "created_at": "2026-12-03T20:36:30.122837+03:00",
      "members": []
    }
  }
}
```

В реальном событии `members` содержит актуальный список участников. Клиент может добавить чат в список без полной перезагрузки `GET /chats`.

## Отправка сообщения: `message`

### Событие клиента

```json
{
  "type": "message",
  "request_id": "req-1",
  "data": {
    "chat_id": "2b0bde61-8a49-4620-9b16-f8a04298978a",
    "client_message_id": "cm-1",
    "content_type": "text",
    "payload": "hello bob",
    "encryption": {
      "algorithm": "none"
    },
    "key_envelopes": []
  }
}
```

Поля `data`:

| Поле | Обязательность | Назначение |
|---|---|---|
| `chat_id` | обязательное | UUID чата. |
| `client_message_id` | необязательное | Идемпотентный ID клиента, до 128 символов. Рекомендуется генерировать UUID на клиенте. |
| `content_type` | необязательное | Тип содержимого, по умолчанию `text`. |
| `payload` | обязательное | Содержимое сообщения. Для plaintext сейчас это открытый текст. Сервер не интерпретирует значение. |
| `encryption` | необязательное | JSON-объект метаданных. По умолчанию `{"algorithm":"none"}`. |
| `key_envelopes` | необязательное | Ключи сообщения, зашифрованные для участников; для plaintext не используется. |

Ограничения прототипа:

- `payload` — до 32 KiB;
- `encryption` — до 8 KiB;
- WebSocket-сообщение целиком — до `WS_MAX_MESSAGE_BYTES`, по умолчанию 64 KiB.

### Прямой ответ отправителю: `message_saved`

Сервер сначала сохраняет сообщение в PostgreSQL и только затем подтверждает отправку и выполняет рассылку.

```json
{
  "type": "message_saved",
  "request_id": "req-1",
  "data": {
    "created": true,
    "message": {
      "id": "9d0389b2-56cc-42d0-abfb-f12638f19a83",
      "chat_id": "2b0bde61-8a49-4620-9b16-f8a04298978a",
      "sender_id": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
      "client_message_id": "cm-1",
      "seq": 1,
      "content_type": "text",
      "payload": "hello bob",
      "encryption": {"algorithm": "none"},
      "key_envelopes": [],
      "receipts": [
        {
          "message_id": "9d0389b2-56cc-42d0-abfb-f12638f19a83",
          "user_id": "2274df87-35cc-4ca0-827e-06f214715c3d",
          "status": "sent",
          "updated_at": "2026-12-03T20:37:19.880484+03:00"
        }
      ],
      "created_at": "2026-12-03T20:37:19.880484+03:00"
    }
  }
}
```

Если повторно отправить тот же `client_message_id` в том же чате от того же пользователя, сервер вернёт уже существующее сообщение с `"created": false` и не будет повторно рассылать его участникам.

### realtime-событие участникам: `message`

Все активные подключения членов чата, кроме подключения, инициировавшего отправку, получают:

```json
{
  "type": "message",
  "data": {
    "message": {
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
  }
}
```

Отправляющее подключение использует `message_saved` как подтверждение. Другие подключения того же пользователя получают обычное событие `message` и могут синхронизировать дополнительные устройства.

## Статусы сообщений

Возможные recipient-статусы:

- `sent` — сообщение сохранено, но пользователь не был online или ещё не получил realtime-событие;
- `delivered` — событие было отправлено в активное подключение пользователя;
- `read` — пользователь прочитал сообщение.

В прототипе `delivered` выставляется сервером, когда realtime-событие поставлено в очередь на отправку активному WebSocket-подключению. При подключении пользователя все его сообщения в статусе `sent` помечаются `delivered`. Это упрощение прототипа, а не строгое клиентское подтверждение обработки.

### Событие клиента: `message_status`

```json
{
  "type": "message_status",
  "request_id": "ack-1",
  "data": {
    "message_id": "9d0389b2-56cc-42d0-abfb-f12638f19a83",
    "status": "read"
  }
}
```

Клиент может отправлять `delivered` или `read`. Обычно клиенту достаточно отправлять только `read`, потому что `delivered` выставляется сервером.

`read` имеет read-up-to семантику: если пользователь прочитал сообщение с `seq=N`, все предыдущие входящие сообщения этого чата также переводятся в `read`, а `last_read_seq` обновляется.

### Событие сервера: `status_update`

```json
{
  "type": "status_update",
  "data": {
    "chat_id": "2b0bde61-8a49-4620-9b16-f8a04298978a",
    "receipt": {
      "message_id": "9d0389b2-56cc-42d0-abfb-f12638f19a83",
      "user_id": "2274df87-35cc-4ca0-827e-06f214715c3d",
      "status": "read",
      "delivered_at": "2026-12-03T20:37:19.886188+03:00",
      "read_at": "2026-12-03T20:37:19.891404+03:00",
      "updated_at": "2026-12-03T20:37:19.891404+03:00"
    }
  }
}
```

## Синхронизация чата: `sync_chat`

Используется после переподключения, если клиент мог пропустить realtime-события.

### Событие клиента

```json
{
  "type": "sync_chat",
  "request_id": "sync-1",
  "data": {
    "chat_id": "2b0bde61-8a49-4620-9b16-f8a04298978a",
    "after_seq": 10,
    "limit": 100
  }
}
```

- `after_seq` — последний обработанный клиентом `seq`; если опустить или передать `0`, сервер вернёт сообщения с начала истории;
- `limit` — необязательный, по умолчанию `100`, максимум `500`.

### Ответ сервера: `sync_result`

```json
{
  "type": "sync_result",
  "request_id": "sync-1",
  "data": {
    "chat_id": "2b0bde61-8a49-4620-9b16-f8a04298978a",
    "after_seq": 10,
    "latest_seq": 12,
    "has_more": false,
    "messages": []
  }
}
```

`messages` содержит те же объекты, что и REST API. Если `has_more=true`, нужно повторить синхронизацию с `after_seq` равным `seq` последнего принятого сообщения.

## Публичные ключи

### Сохранение ключа: `set_pubkey`

```json
{
  "type": "set_pubkey",
  "request_id": "key-1",
  "data": {
    "public_key": "-----BEGIN PUBLIC KEY-----\n...\n-----END PUBLIC KEY-----"
  }
}
```

Ответ текущему подключению и уведомление остальным online-пользователям имеют тип `pubkey`:

```json
{
  "type": "pubkey",
  "request_id": "key-1",
  "data": {
    "user_id": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
    "public_key": "-----BEGIN PUBLIC KEY-----\n...\n-----END PUBLIC KEY-----"
  }
}
```

Уведомления другим пользователям отправляются без `request_id`.

### Запрос ключа: `get_pubkey`

```json
{
  "type": "get_pubkey",
  "request_id": "key-2",
  "data": {
    "user_id": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af"
  }
}
```

Ответ:

```json
{
  "type": "pubkey",
  "request_id": "key-2",
  "data": {
    "user_id": "28115f8c-9a37-4b61-8c5b-6703eb4bd1af",
    "public_key": null
  }
}
```

## error

Если событие невалидно или сервер не смог его обработать:

```json
{
  "type": "error",
  "request_id": "req-1",
  "data": {
    "code": "not_chat_member",
    "message": "current user is not a chat member"
  }
}
```

Типичные коды:

- `invalid_event` — пустой `type`;
- `unknown_event` — неизвестный `type`;
- `invalid_data` — `data` не соответствует схеме;
- `invalid_request` — ошибка валидации полей;
- `chat_not_found` — чат не найден;
- `not_chat_member` — пользователь не участник чата;
- `receipt_not_found` — текущий пользователь не является получателем сообщения;
- `internal_error` — внутренняя ошибка сервера.

## Минимальный клиентский пример

```js
const ws = new WebSocket(
  `ws://localhost:8080/ws?token=${encodeURIComponent(token)}`
);

ws.addEventListener('message', (event) => {
  const envelope = JSON.parse(event.data);

  switch (envelope.type) {
    case 'online_list':
      console.log('online', envelope.data.user_ids);
      break;
    case 'chat':
      console.log('new chat', envelope.data.chat);
      break;
    case 'message':
      console.log('new message', envelope.data.message);
      break;
    case 'message_saved':
      console.log('saved', envelope.data.message, envelope.data.created);
      break;
    case 'status_update':
      console.log('status', envelope.data.receipt);
      break;
    case 'error':
      console.error(envelope.data);
      break;
  }
});

function sendMessage(chatId, text) {
  ws.send(JSON.stringify({
    type: 'message',
    request_id: crypto.randomUUID(),
    data: {
      chat_id: chatId,
      client_message_id: crypto.randomUUID(),
      content_type: 'text',
      payload: text,
      encryption: {algorithm: 'none'}
    }
  }));
}
```
