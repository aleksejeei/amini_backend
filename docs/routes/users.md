# Пользователи, устройства и резервные копии

Все маршруты требуют [Bearer](README.md). См. [вход и переключение аккаунтов](auth.md), [шифрование](../encryption.md). Невалидные параметры → `400 VALIDATION_ERROR`, недоступный пользователь, устройство или backup → `404 RESOURCE_NOT_FOUND` там, где ищется конкретная запись.

## `GET /users`

`GET /users?q=al&limit=1` — активные пользователи по префиксу без учёта регистра. Все query необязательны: `q` до 50 символов `[A-Za-z0-9_.-]`, пустой означает всех; `limit` 1–50 (50); `cursor` — непрозрачный `next_cursor` предыдущей страницы с тем же `q`. Сортировка по нормализованному имени, затем ID. Текущего пользователя клиент исключает из выбора собеседника сам.

```json
{"items":[{"id":"11111111-1111-4111-8111-111111111111","username":"alex","online":true,"created_at":1735689600000}],"next_cursor":"YWxleA"}
```

`200`, `next_cursor:""` — конец. `online` не означает наличия ключей.

## `GET /users/{user_id}/keys`

`200` для активного пользователя, в том числе себя. Только неотозванные устройства **с опубликованным ключом**. `devices:[]` допустимо и отличается от `404`. WS-эквивалент `get_pubkey` → `pubkey`.

```json
{"user_id":"11111111-1111-4111-8111-111111111111","devices":[{"device_id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa","pubkey":"<Base64 SPKI>","fingerprint":"<64 lowercase hex>"}]}
```

Не путать `pubkey` с `key` сообщения. Для отправки собрать объединение `devices` по всем участникам, не ограничиваться одним устройством на человека.

## `GET /devices`

`200`, полный список своих регистраций без пагинации, включая отозванные. `current` сравнивает с JWT, `last_seen_at` и `revoked_at` — Unix ms или `null`. До публикации `pubkey` и `fingerprint` — пустые строки.

```json
{"items":[{"device_id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa","user_id":"11111111-1111-4111-8111-111111111111","name":"iPhone","pubkey":"","fingerprint":"","created_at":1735689600000,"last_seen_at":1735689600000,"revoked_at":null,"current":true}]}
```

## `POST /devices`

Не создаёт устройство! Для **текущего** ID из Bearer публикует или заменяет ключ. `{"pubkey":"<Base64 DER SPKI>"}` → `201 {"device_id":"<uuid>","fingerprint":"<64 lowercase hex>"}` даже при замене. RSA строго 2048 или 3072 бит, поле до 8192 байт; `device_id` в теле не принимается. WS-эквивалент `set_pubkey` → `pubkey_saved`. Повторная запись при существующем ключе порождает `key_changed`; не делать при каждом refresh. История не переупаковывается.

## `PATCH /devices/{device_id}`

`{"name":"Laptop"}` (1–128 кодовых точек после trim) → `200` и **один объект** в формате элемента `GET /devices`, без `items`. Меняет только имя своего устройства, не ключ.

## `DELETE /devices/{device_id}`

Без тела → `204`. Отзыв своего устройства завершает его сессии и WS, удаляет push-подписку, исключает устройство из будущего `keys[]`. При отзыве текущего очищается cookie. Не применять для обычного logout.

## Копии ключей

Отдельно от серверного бэкапа БД. ID в пути — **своё** устройство, не обязательно текущее. Ответ `Backup`:

```json
{"device_id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa","encrypted_blob":"<Base64>","created_at":1735689600000,"updated_at":1735689600000}
```

- `PUT /devices/{device_id}/key-backup` — `{"encrypted_blob":"<Base64>"}` → `200 Backup`. Одна копия на устройство; перезаписывает прежнюю. Непустой стандартный Base64, до `KEY_BACKUP_MAX_BYTES` (65536 байт после декодирования), иначе `400 VALIDATION_ERROR`. Формат и контрольный пример: [amini-key-backup-1](recovery.md).
- `GET /me/key-backups` → `200`, объект с массивом `items` из `Backup`, новые по `updated_at` первыми; при отсутствии `{"items":[]}`.
- `DELETE /devices/{device_id}/key-backup` без тела → `204`; отсутствующая копия → `404 RESOURCE_NOT_FOUND`. Не отзывает устройство.

`encrypted_blob` для backend непрозрачен. Передавать только зашифрованную копию. Скачивание не добавляет конверты к старым сообщениям; [границы восстановления](../encryption.md).
