# Admin и audit routes

Все маршруты требуют [Bearer](README.md). Системная роль аккаунта не связана с ролью в группе.

Роли:

- `admin` — управление пользователями и чтение audit;
- `auditor` — read-only доступ к audit;
- `user` — доступ запрещён.

## `GET /admin/users`

Только `admin`. Без тела, максимум 200 последних по `CreatedAt`, без пагинации. `200`. **Исключение текущей реализации:** внутри `items` здесь и в `/audit` backend сериализует имена полей Go (PascalCase) и время RFC3339 с возможной дробной частью, не `snake_case` и не Unix ms. Новые контракты не должны повторять это отклонение.

```json
{"items":[{"ID":"<uuid>","Username":"Alex","UsernameNormalized":"alex","Status":"active","Role":"user","ConsentPolicyVersion":"1.0","ConsentAt":"2026-01-01T00:00:00Z","CreatedAt":"2026-01-01T00:00:00Z","UpdatedAt":"2026-01-01T00:00:00Z","DeletedAt":null}]}
```

## User lifecycle

Только `admin`, UUID в пути, без тела. Статусы аккаунта: `active`, `blocked`, `deleted`.

- `POST /admin/users/{user_id}/block` — блокирует пользователя и отзывает sessions;
- `POST /admin/users/{user_id}/unblock` — возвращает заблокированному статус `active`, не восстанавливает сессии;
- `POST /admin/users/{user_id}/delete` — тот же необратимый процесс, что и [DELETE /me](messages.md).

Response: `204 No Content`.

Администратор не может заблокировать или удалить сам себя через эти endpoint'ы. Блокировка/удаление также отключает активные WebSocket connections пользователя. Действия записываются в audit log.

## `GET /audit`

Доступно `admin` и `auditor`. Сам факт чтения audit журналируется.

Query filters:

- `actor_user_id` — UUID действовавшего пользователя;
- `event_type`;
- `object_type`;
- `object_id`;
- `request_id`;
- `from` / `until` в RFC3339, обе границы включены;
- `before_seq` — положительное целое, строго меньше этого номера;
- `limit` 1–500, default 200.

Все фильтры необязательны, точные совпадения объединяются через AND. `GET /audit?event_type=auth.login&limit=50` → `200`, новые первыми. Для следующей страницы передать `before_seq` со значением `Sequence` последнего элемента и те же фильтры. Отдельного курсора нет.

```json
{"items":[{"Sequence":1,"OccurredAt":"2026-01-01T00:00:00Z","EventType":"auth.login","ObjectType":"session","ObjectID":"<uuid>","Result":"success","RequestID":"req-example-42","Metadata":{},"EntryHash":"<hex>"}]}
```

## `GET /admin/metrics`

Доступно `admin` и `auditor`. `200 text/plain; version=0.0.4; charset=utf-8` — тот же Prometheus text format, что и `/metrics`, но доступ контролируется ролью. `503 SERVICE_UNAVAILABLE`, если метрики отключены. Для сбора из внутренней сети использовать `/metrics`.

## `GET /audit/verify`

Доступно `admin` и `auditor`. Пересчитывает hash chain от первой записи до последней.

```json
{"valid": true, "last_sequence": 123}
```

`200` даже при `valid:false`: это несовпадение хеша или связи записей. `last_sequence` — последний проверенный номер при успехе (0 для пустого журнала) либо номер первой проблемной записи. Проверка также журналируется.

## Ошибки

- `403 ACCESS_DENIED` — недостаточно роли;
- `400 VALIDATION_ERROR` — некорректный ID в пути, попытка заблокировать/удалить себя, неверный лимит, курсор или время;
- `404 RESOURCE_NOT_FOUND` — неизвестный пользователь при изменении статуса;
- `401 TOKEN_INVALID`/`TOKEN_EXPIRED` — общая auth middleware ошибка.
