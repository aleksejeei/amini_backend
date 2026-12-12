# История, синхронизация и данные аккаунта

Все маршруты требуют [Bearer](README.md). Отправка, `ack` и `read` выполняются только через [WebSocket](../websocket.md). [Единый профиль расшифровки](../encryption.md) для истории, WS и sync.

Для добавления конвертов из собственной резервной копии используется отдельный [GET и POST /history/recovery](recovery.md). После переноса обновить историю, а не ждать событий `/sync`.

## `GET /history`

Query:

- `chat_id` или `to` (UUID собеседника для существующего direct). Передавать один; при наличии обоих приоритет у `chat_id`;
- `before` — неотрицательные Unix ms или непрозрачный `next_cursor` предыдущей страницы. Без него загружается последняя страница;
- `limit` 1–200, default 50;
- необязательные фильтры: `sender_id` (UUID), `type=text|file`, `from`, `until` (неотрицательные Unix ms, границы включены). По содержимому сервер не ищет.

`GET /history?to=22222222-2222-4222-8222-222222222222&limit=50` → `200` (условные значения криптополей):

```json
{"items":[{"id":"<uuid>","chat_id":"<id>","sender_id":"<uuid>","sender_device_id":"<uuid>","client_msg_id":"<uuid>","seq":123,"type":"text","data":"<Base64>","iv":"<Base64>","key":"<Base64>","mentions":[],"created_at":1735689600000,"available":true,"status":"sent"}],"next_cursor":""}
```

Порядок внутри страницы — от старых к новым по `(created_at, id)`. Для более старой передать `before=<next_cursor>` с прежними фильтрами и добавить страницу **в начало**. `next_cursor:""` — конец. Не собирать курсор из отображаемой даты: есть привязка к ID. Одинаковые миллисекунды требуют внимания: текущий курсор округляет время до мс, а БД хранит более точное время; при плотном потоке возможны пропуски. Для восстановления доставки использовать также `/sync`.

`available:true` означает наличие конверта для текущего устройства, не успешную проверку GCM. При `false` отсутствуют `data`, `iv`, `key`, остальные поля сохраняются. Если пользователь вступил позже, сообщения до `visible_from_seq` вообще не возвращаются. `status` агрегирован по другим пользователям: `read`, если прочёл хотя бы один, иначе `delivered`, если кто-то подтвердил, иначе `sent`. Это не отчёт о прочтении всеми.

Неверные фильтры → `400 VALIDATION_ERROR`. Чат отсутствует или недоступен по членству → `404 RESOURCE_NOT_FOUND`. До первого сообщения direct может ещё не существовать.

## `GET /sync`

`GET /sync?since_seq=0&limit=200` → `200`. Только события из журнала текущего устройства с `seq > since_seq`, по возрастанию. `since_seq` по умолчанию 0, неотрицательный; `limit` 1–500, по умолчанию 200. Неверные параметры → `400 VALIDATION_ERROR`.

```json
{"events":[{"seq":130,"type":"unread_update","payload":{"chat_id":"<id>","count":2}}],"last_seq":130,"has_more":false}
```

1. Хранить курсор для `(сервер, user_id, device_id)`. После подключения начать с локального курсора, не с `auth_ok.last_seq`: иначе пропустите ещё не обработанные события.
2. Диспетчеризовать `events[].type` и `payload` как [серверные WS-события](../websocket.md). `message` и `message_sync` содержат `payload.id` (ID сообщения) и `payload.seq` (позиция сообщения); внешний `events[].seq` — позиция **события**. Не взаимозаменяемы. У sync нет WS correlation ID.
3. Сохранять изменения и позицию после успешной обработки. Не пропускать молча ошибки декодирования. Дедуплицировать сообщения по `id`, учитывать возможную одновременную доставку через WS. Пока `has_more:true`, запрашивать `since_seq=last_seq`. Пустая страница сохраняет переданный курсор. Пропуски чисел нормальны: последовательность общая.
4. Это не архив всех сообщений. На отправляющем устройстве нет собственного `message_sync`; сверять исходящие с историей. После длительного offline перечитать чаты и историю: `DEVICE_EVENT_RETENTION` по умолчанию 30 суток, `RETENTION_DAYS` сообщений — 365.

## `GET /me/export`

Без тела, `200 application/json`, без `items` и пагинации. Верхний уровень:

| Поле | Содержимое |
|---|---|
| `exported_at` | Unix ms |
| `user` | Объект `id, username, status, role, consent_policy_version, consent_at, created_at` |
| `devices` | Массив `id, name, pubkey, key_algorithm, fingerprint, created_at, last_seen_at, revoked_at` |
| `chats` | Массив `id, type, title, created_at, role, joined_at, left_at, visible_from_seq, last_read_seq` |
| `messages_sent` | Только отправленные: `id, chat_id, sender_device_id, client_msg_id, seq, type, data, iv, mentions, created_at` |
| `files` | Метаданные `id, chat_id, size, created_at` |
| `push_subscriptions` | `id, device_id, created_at, updated_at`, без endpoint |
| `key_backups` | `device_id, encrypted_size, created_at, updated_at`, без blob |

Экспорт содержит чувствительные данные. Это не перенос истории: отсутствуют `key` сообщений и содержимое файлов.

## `DELETE /me`

Без тела. Необратимое удаление текущего аккаунта, не logout. `204` и очистка cookie: сервер анонимизирует имя, очищает хеш пароля, отзывает устройства и сессии, отключает WS, удаляет push-подписки и ставит отложенную очистку в очередь (30 суток). Это не удаляет уже полученные копии на других устройствах.
