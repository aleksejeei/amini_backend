# Чаты, группы, вложения и Web Push

Все маршруты требуют [Bearer](README.md). Управление ключами и [key backup](users.md) вынесены отдельно. `chat_id` для direct — 64 строчные hex-цифры, для группы — UUID.

## Получение чатов

- `GET /chats` — все текущие членства, `GET /groups` — только группы. `200`, без пагинации, новые по дате создания чата первыми, не по последнему сообщению. Пример списка:

```json
{"items":[{"id":"90b3f6e0fe9888c051f30305c43f6b8ab04e99944980f8715cc9f6e6b7fe9503","type":"direct","title":null,"created_by":"11111111-1111-4111-8111-111111111111","created_at":1735689600000,"unread_count":1,"notifications_muted":false}]}
```

- `GET /chats/{chat_id}` — direct или группа. `GET /groups/{chat_id}` — только группа, для direct `404 RESOURCE_NOT_FOUND`. `200`, объект без `items`, вместо счётчика — текущие участники:

```json
{
  "id":"90b3f6e0fe9888c051f30305c43f6b8ab04e99944980f8715cc9f6e6b7fe9503",
  "type":"direct","title":null,"created_by":"11111111-1111-4111-8111-111111111111","created_at":1735689600000,
  "members":[
    {"user_id":"11111111-1111-4111-8111-111111111111","role":"member","joined_at":1735689600000,"visible_from_seq":0,"last_read_seq":0,"notifications_muted":false},
    {"user_id":"22222222-2222-4222-8222-222222222222","role":"member","joined_at":1735689600000,"visible_from_seq":0,"last_read_seq":0,"notifications_muted":false}
  ]
}
```

`created_by` — создатель, не обязательно собеседник! В direct брать другой `members[].user_id`. В группе `type:"group"`, `title` — название, роли `owner`, `admin`, `member`. `visible_from_seq` — нижняя включительная граница истории, `last_read_seq` — позиция чтения сообщений, не курсор sync.

**Новый direct:** отправить [WS `message`](../websocket.md) с `to` активного собеседника, не собственного пользователя. ID известен до отправки по [формуле SHA-256](../encryption.md). Сервер находит либо создаёт чат при разрешении адресата, ещё до проверки криптополей, поэтому возможен чат без сообщений. `GET /history?to=...` чат не создаёт.

## Создание группы и изменение состава

`POST /groups`:

```json
{"name":"Team","member_ids":["22222222-2222-4222-8222-222222222222"]}
```

`201 {"chat_id":"ffffffff-ffff-4fff-8fff-ffffffffffff"}`. Имя 1–100 кодовых точек после trim. Создатель автоматически `owner`; до 49 других активных пользователей, допустим пустой список. Повторяющиеся ID и создатель при подсчёте игнорируются. Состав читать через `GET /groups/{chat_id}`.

| Метод и путь | Тело | Кто может выполнить | Успех |
|---|---|---|---|
| `POST /groups/{chat_id}/members` | `{"user_id":"<uuid>","role":"member"}`; `role` необязательна, `member` по умолчанию или `admin` | `owner`, `admin` | 204 |
| `PATCH /groups/{chat_id}/members/{user_id}` | `{"role":"admin"}` либо `{"role":"member"}` | Только `owner`, не для владельца | 204 |
| `DELETE /groups/{chat_id}/members/{user_id}` | Без тела | `owner`, `admin`; нельзя исключить владельца | 204 |
| `PATCH /chats/{chat_id}/notifications` | `{"muted":true}` или `{"muted":false}`; поле `muted` обязательно, `{}` и `null` отклоняются с `400` | Сам активный участник, включая direct | 204 |

Роли группы не зависят от системной роли. После `group_updated` перечитать состав и ключи. Новый участник не видит историю до вступления; исключённый не имеет доступа к чату и не входит в будущую рассылку. Это не удаляет скачанные им сообщения.

Ошибки: `400 VALIDATION_ERROR` (форма, роль, лимит, не группа при изменении состава), `403 ACCESS_DENIED` (права), `404 RESOURCE_NOT_FOUND` (нет чата, членства или пользователя), `409 CONFLICT` (повторное добавление).

## Файлы

`POST /files` — `multipart/form-data` с boundary, не JSON. Нужен существующий чат и активное членство. В новом direct сначала создать чат сообщением. Части:

| Поле | Содержимое |
|---|---|
| `chat_id` | ID чата, не `to` |
| `declared_type` | MIME без параметров, например `text/plain`; виден серверу, проверяется по `FILE_ALLOWED_TYPES` |
| `file` | Зашифрованные байты, не Base64; нейтральное имя `encrypted-blob`, `application/octet-stream` |

`201 {"file_id":"dddddddd-dddd-4ddd-8ddd-dddddddddddd","size":22}`. Лимит `FILE_MAX_BYTES` (по умолчанию 25 MiB) относится к зашифрованным байтам; на всю multipart-форму допускается ещё 1 MiB. Список типов зависит от конфигурации: в `.env.example` PNG, JPEG, GIF, WebP, PDF, `text/plain`, ZIP. Сервер не проверяет реальный MIME внутри. Загрузка сама не создаёт сообщения: отправить [зашифрованное описание](../encryption.md) как WS `type:"file"`.

`GET /files/{file_id}` → `200 application/octet-stream`, `Content-Length`, `Content-Disposition: attachment; filename="encrypted-blob"`. Получатель должен быть активным участником. Срок хранения файлов по умолчанию 30 дней, может быть меньше срока хранения сообщения.

Ошибки: `400 VALIDATION_ERROR`, `403 ACCESS_DENIED`, `404 RESOURCE_NOT_FOUND`, `413 FILE_TOO_LARGE`, `415 UNSUPPORTED_FILE_TYPE`.

## Web Push

`GET /push/config` — клиентская конфигурация Web Push, `200`:

```json
{"enabled":true,"vapid_public_key":"base64url"}
```

При выключенной отправке: `{"enabled":false,"vapid_public_key":null}`. `vapid_public_key` — публичный VAPID application server key в Base64URL **без padding**, несжатая точка P-256 длиной 65 байт. Он не секретный, не является `keys.p256dh` подписки и не относится к RSA-ключам E2EE; приватный VAPID key API не возвращает.

Перед включением уведомлений клиент запрашивает этот маршрут. При `enabled:false` переключатель уведомлений не активировать. При `enabled:true` передать ключ в `pushManager.subscribe({userVisibleOnly:true, applicationServerKey: ...})`; для браузерной совместимости преобразовать Base64URL в `Uint8Array`. Пользователь не должен вводить ключ вручную. Если существующая browser subscription создана с другим `subscription.options.applicationServerKey`, сначала выполнить `unsubscribe()`, затем подписаться заново с актуальным ключом.

`POST /push/subscribe`:

```json
{"endpoint":"https://push-service/...","keys":{"p256dh":"base64url","auth":"base64url"}}
```

Создаёт или обновляет подписку текущего устройства → `201 {"subscribed":true}`. Абсолютный HTTPS endpoint до 2048 байт; не журналировать URL. Обе строки — Base64URL **без padding**: `p256dh` — несжатая точка P-256, 65 байт, `auth` — 16 байт. Это не пара RSA для сообщений. Тело формировать только из `endpoint` и `keys`; не отправлять browser `PushSubscription` целиком с `expirationTime`, потому что неизвестные поля отклоняются. `400 VALIDATION_ERROR`, `409 CONFLICT` при занятом endpoint.

`DELETE /push/subscribe` без тела → `204`, удаляет подписку текущего устройства.

Успех регистрации не гарантирует отправку: сначала проверить `GET /push/config`. При включённой доставке содержимое нейтральное: `{"type":"message","title":"Новое сообщение","chat_id":"<id>","message_id":"<uuid>"}`. `muted` подавляет Web Push, кроме явного упоминания в `mentions`. Не путать с WS-событием `notification`.
