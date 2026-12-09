# Admin и audit routes

Все routes требуют `Authorization: Bearer <access_token>`.

Роли:

- `admin` — управление пользователями и чтение audit;
- `auditor` — read-only доступ к audit;
- `user` — доступ запрещён.

## `GET /admin/users`

Только `admin`. Возвращает пользователей с техническим статусом и ролью:

```json
{"items": [{"id":"uuid","username":"alex","status":"active","role":"user","created_at":"2026-01-01T00:00:00Z"}]}
```

## User lifecycle

Только `admin`:

- `POST /admin/users/{user_id}/block` — блокирует пользователя и отзывает sessions;
- `POST /admin/users/{user_id}/unblock` — возвращает статус `active`;
- `POST /admin/users/{user_id}/delete` — запускает тот же privacy deletion workflow, что и `DELETE /me`.

Response: `204 No Content`.

Администратор не может заблокировать или удалить сам себя через эти endpoint'ы. Блокировка/удаление также отключает активные WebSocket connections пользователя. Действия записываются в audit log.

## `GET /audit`

Доступно `admin` и `auditor`. Сам факт чтения audit журналируется.

Query filters:

- `actor_user_id`;
- `event_type`;
- `object_type`;
- `object_id`;
- `request_id`;
- `from` / `until` в RFC3339;
- `before_seq` для keyset pagination;
- `limit` 1–500, default 200.

Response:

```json
{"items": [{"sequence": 1, "occurred_at": "2026-01-01T00:00:00Z", "event_type": "auth.login", "result": "success", "metadata": {}, "entry_hash": "hex"}]}
```

## `GET /admin/metrics`

Доступно `admin` и `auditor` с действующим access token. Возвращает тот же Prometheus text format, что и infrastructure `/metrics`, но доступ контролируется ролью, а не только CIDR. Используется для ручной auditor-проверки; Prometheus scraping должен идти через `/metrics` из внутренней сети.

## `GET /audit/verify`

Доступно `admin` и `auditor`. Пересчитывает hash chain от первой записи до последней.

```json
{"valid": true, "last_sequence": 123}
```

`false` означает повреждение chain или несоответствие записи сохранённому hash. Verification также журналируется.

## Ошибки

- `403 ACCESS_DENIED` — недостаточно роли;
- `422 VALIDATION_ERROR` — некорректный user id/filter;
- `401 TOKEN_INVALID`/`TOKEN_EXPIRED` — общая auth middleware ошибка.
