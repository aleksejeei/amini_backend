# WebSocket protocol v1.1

## `GET /ws`

HTTP Upgrade → `101`. Использовать WSS в production. Переданный `Origin` должен быть разрешён. JWT в URL/query запрещён (`?token=...` отклоняется HTTP 400). Cookie или HTTP Bearer не заменяет первое событие. Один JSON-документ на текстовое сообщение WS, максимум 256 KiB на входящее серверу сообщение **вместе с keys**. Общая форма:

```json
{"type":"auth","id":"auth-1","payload":{"token":"<access-JWT>"}}
```

`id` — строка корреляции, задавать уникальную на каждый запрос. Прямой ответ или `error` возвращает этот `id`. У самостоятельных событий ID генерирует сервер. Не путать его с `client_msg_id` (идемпотентность) и `payload.id` входящего сообщения (ID записи). Серверные события могут перемежаться с ответами, включая `presence` до `auth_ok`.

## Подключение и продление

1. В течение `WS_AUTH_TIMEOUT` (5 с) первым отправить `auth` как выше. `token` — сама строка JWT без `Bearer `. До успешного ответа не отправлять команды.
2. `auth_ok` → сверить пользователя и устройство, восстановить [sync](routes/messages.md) с локальной позиции. `last_seq` — серверная отметка для устройства, не подтверждение чтения. `online_list` — массив UUID пользователей.

```json
{"type":"auth_ok","id":"auth-1","payload":{"user_id":"<uuid>","device_id":"<uuid>","session_id":"<uuid>","last_seq":120,"online_list":["<uuid>"]}}
```

3. За минуту или меньше до истечения сервер присылает `token_expiring` с `{"expires_at":1735689600000,"expires_in":59}` (Unix ms и секунды). Выполнить [HTTP refresh](routes/auth.md), затем `{"type":"reauth","id":"auth-2","payload":{"token":"<new-JWT>"}}`. Только тот же пользователь и устройство. Ответ `auth_ok` содержит лишь `user_id`, `device_id`, `session_id`. Если сокет уже закрыт — новое соединение и `auth`.

## Ключи, присутствие и ping

В таблицах показано содержимое `payload`, не полная обёртка.

| Команда | Отправить | Ответ |
|---|---|---|
| `set_pubkey` | `{"pubkey":"<Base64 SPKI>"}` | `pubkey_saved` → `{"device_id":"<uuid>","fingerprint":"<hex>"}` |
| `get_pubkey` | `{"user_id":"<uuid>"}` | `pubkey` → `{"user_id":"<uuid>","devices":[{"device_id":"<uuid>","pubkey":"<Base64 SPKI>","fingerprint":"<hex>"}]}` |
| `online_list` | `{}` | `online_list` → `{"user_ids":["<uuid>"]}` |
| `ping` | `{}` | `pong` → `{"time":1735689600000}` |

Контракт ключей совпадает с [HTTP](routes/users.md); это альтернативные операции, не два обязательных шага. `presence` → `{"user_id":"<uuid>","online":true}` при первом подключении и `false` спустя 10 с после последнего отключения, если не было переподключения. Протокольный Ping сервера раз в 30 с требует стандартного Pong независимо от прикладного `ping`.

## Отправка `message`

Пример формы для одного своего и одного чужого устройства. Значения в угловых скобках — подстановки; [настоящие криптографические векторы](e2ee-vectors.json) и [правила E2EE](encryption.md) приведены отдельно.

```json
{
  "type":"message","id":"send-1",
  "payload":{
    "client_msg_id":"cccccccc-cccc-4ccc-8ccc-ccccccccccc0",
    "to":"22222222-2222-4222-8222-222222222222",
    "type":"text","data":"<Base64 ciphertext+tag>","iv":"<Base64 IV>",
    "keys":[
      {"device_id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa","key":"<wrapped for sender>"},
      {"device_id":"bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb","key":"<wrapped for recipient>"}
    ],
    "mentions":[]
  }
}
```

- Ровно одно поле `to` (UUID другого пользователя, direct) либо `chat_id` (существующий чат). Для группы заменить `to` на `chat_id`. `sender_id` и `sender_device_id` определяет сервер из сессии.
- `client_msg_id` — новый UUID на логическое сообщение, не на попытку. Внутренний `type` — `text` или `file`; сами байты вложения в WS не передаются.
- `data` — непустой стандартный Base64, не более 16384 байт **после** декодирования. `iv` — ровно 12 байт. `keys` — по одному конверту на каждое неотозванное устройство с ключом у каждого текущего участника, включая отправляющее. Сервер проверяет размер обёртки 256–512 байт; реальные значения профиля — 256/384.
- `mentions` — массив UUID участников, при отсутствии `[]`. Видны серверу. Не отправлять имена или текст. Упоминание влияет на Web Push.
- Ответ на другое сообщение не имеет внешнего WS-поля. Необязательный `reply_to` находится внутри зашифрованного plaintext `data` и описан в [профиле E2EE](encryption.md); сервер не расшифровывает его, не валидирует и не возвращает отдельно.

Успех у отправителя:

```json
{"type":"message_saved","id":"send-1","payload":{"client_msg_id":"cccccccc-cccc-4ccc-8ccc-ccccccccccc0","message_id":"eeeeeeee-eeee-4eee-8eee-eeeeeeeeeee0","chat_id":"90b3f6e0fe9888c051f30305c43f6b8ab04e99944980f8715cc9f6e6b7fe9503","seq":100,"created_at":1735689600000,"status":"sent","duplicate":false}}
```

`message_saved` — прямой ответ, не запись sync. У адресата `message`, на **других** устройствах отправителя `message_sync` с той же структурой, но собственной обёрткой `key`:

```json
{"type":"message","id":"<event-uuid>","payload":{"id":"eeeeeeee-eeee-4eee-8eee-eeeeeeeeeee0","chat_id":"90b3f6e0fe9888c051f30305c43f6b8ab04e99944980f8715cc9f6e6b7fe9503","sender_id":"11111111-1111-4111-8111-111111111111","sender_device_id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa","client_msg_id":"cccccccc-cccc-4ccc-8ccc-ccccccccccc0","seq":100,"type":"text","data":"<Base64>","iv":"<Base64>","key":"<Base64>","mentions":[],"created_at":1735689600000}}
```

В доставке **нет** `keys`, `available`, `status`, `to`. Идентификатор сообщения здесь `payload.id`, в подтверждении `payload.message_id`. На отправляющее устройство второй экземпляр не приходит; его конверт доступен в истории.

### Повторы

- Ключ идемпотентности — `(sender_device_id, client_msg_id)`. При пропавшем ответе проверить историю. Для повтора менять можно внешний `id`. Сохранить адрес, тип, `data`, `iv`, последовательность `mentions` и все пары `device_id → key` без повторного шифрования. При совпадении и по-прежнему валидном составе ответ `duplicate:true`, повторной рассылки нет.
- `KEY_MISMATCH` — перечитать участников и все ключи, проверить доверие. Если ранее была попытка с неизвестным исходом, сначала исключить уже состоявшуюся запись по истории: актуальный состав проверяется до поиска дубликата. После однозначного отказа можно пересобрать конверты под тот же `client_msg_id`. При новом шифровании использовать свежие ключ и IV.
- `MESSAGE_REJECTED` не даёт однозначного основания повторять. Проверить регистрацию отправителя, членство, адресата, лимиты и историю. Нельзя исправлять уже сохранённое сообщение повторной отправкой с изменённым содержимым.

## Статусы и фоновые события

`ack` → `{"message_id":"<uuid>"}` подтверждает доставку входящего сообщения, не отправлять для собственного. `read` → `{"chat_id":"<id>","up_to_message_id":"<uuid>"}` отмечает чтение до сообщения этого чата включительно. Оба используют **серверный** ID. Отдельного успешного ответа нет; получение и прочтение считаются на уровне пользователя.

Следующие события, как и `message`/`message_sync`, могут прийти через [sync](routes/messages.md):

| `type` | `payload` и действие |
|---|---|
| `status_update` | `{"message_id":"<uuid>","chat_id":"<id>","status":"delivered","by":"<user_id>","at":1735689600000}`. Доставка идёт отправителю; `read` с верхней границей — другим участникам. Не понижать уже прочитанное. |
| `unread_update` | `{"chat_id":"<id>","count":2}` — абсолютное значение, не приращение |
| `notification` | `{"chat_id":"<id>","message_id":"<uuid>","sender_id":"<uuid>","priority":"normal"}` — отдельное нейтральное уведомление, не второе сообщение |
| `group_updated` | `{"chat_id":"<id>","action":"created","name":"Team"}` либо `{"chat_id":"<id>","action":"add","user_id":"<uuid>","role":"member"}`. Другие действия: `remove`, `role`. Перечитать группу. |
| `device_event` | `{"event":"key_registered","device_id":"<uuid>","fingerprint":"<hex>"}` или `key_changed`; при `device_revoked` без fingerprint. Адресовано владельцу. |

## Ошибки и разрывы

```json
{"type":"error","id":"send-1","payload":{"code":"KEY_MISMATCH","message":"recipient key set does not match active devices"}}
```

Нет HTTP-обёртки `error`, `details` или `request_id`: корреляция по `id`. `BAD_EVENT` — неизвестная команда или неверная форма; ошибки операций — `MESSAGE_REJECTED`, `ACK_REJECTED`, `READ_REJECTED`, `GET_PUBKEY_REJECTED`, `SET_PUBKEY_REJECTED`. `KEY_MISMATCH` выделяется отдельно. Текущий WS-адаптер возвращает `MESSAGE_REJECTED` и при конфликте, и при превышении размера `data`, а не отдельные `CONFLICT`/`MESSAGE_TOO_LONG`. Не анализировать фразу `message` программно.

| Close | Причина и действие |
|---|---|
| 4400 | Не получен корректный первый `auth` вовремя. Исправить протокол. |
| 4401 | JWT не принят, истёк или при `reauth` сменился пользователь/устройство. Восстановить сессию либо войти заново. |
| 4403 | Принудительное закрытие, например logout, отзыв устройства, блокировка. Перепроверить сессию. |
| 4429 | Превышено 30 попыток `message` в минуту на пользователя по всем соединениям. Выдержать паузу. |

После разрыва возможна потеря прямого ответа. Переподключаться с задержкой и восстанавливать журнал через `/sync`, а не только по наличию WS.
