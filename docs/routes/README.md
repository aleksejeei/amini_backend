# Контракт HTTP и WebSocket v1.1

Пути относительно корня backend, без `/api` и `/v1`. Локально `http://localhost:8000` и `ws://localhost:8000/ws`; в production только HTTPS/WSS. Пути без завершающего `/`. `{user_id}`, `{device_id}`, `{file_id}` заменяются UUID; `{chat_id}` — UUID группы либо 64 строчные hex-цифры direct-чата. Не помещать токены в URL.

## Маршруты по задачам

| Задача | Справочник |
|---|---|
| Регистрация, повторный вход, разные аккаунты, refresh, logout, пароль | [Аутентификация](auth.md) |
| Поиск, список устройств, публикация и отзыв, backup | [Пользователи и ключи](users.md) |
| Direct, группы, роли, уведомления, файлы, Web Push | [Чаты](chats.md) |
| Доставка, подтверждение, повторы, статусы, presence | [WebSocket](../websocket.md) |
| Пагинация, восстановление после offline, экспорт, удаление | [История и sync](messages.md) |
| Перенос истории на новое устройство, формат резервной копии | [Восстановление](recovery.md) |
| Управление аккаунтами, аудит, метрики | [Администрирование](admin.md) |
| Какие байты шифровать, формат вложений/ответов и как сравнить два клиента | [Профиль E2EE](../encryption.md) · [векторы](../e2ee-vectors.json) · [разбор iOS](../ios-review.md) |

**Первый обмен:** зарегистрировать обоих → каждому войти со своим `device.name` → обоим опубликовать RSA через `POST /devices` → открыть `/ws`, пройти `auth` → узнать UUID адресата через `GET /users` → получить ключи обоих пользователей → собрать AAD и конверты → отправить WS `message` с `to` → сверить `message_saved` у отправителя и `message` у адресата → проверить `ack`, `read`, `/history` и `/sync`. Отдельного HTTP POST для direct-чата или сообщения нет.

## Общие правила

- Если не указано иное, нужен `Authorization: Bearer <access_token>`. Публичны `/register`, `/login`, `/healthz`, `/readyz`; отдельные механизмы у `/auth/refresh` (cookie), `/ws` (первое событие), `/metrics` (сеть). Сессия, пользователь и устройство проверяются помимо JWT.
- Для тела JSON: `Content-Type: application/json`, UTF-8, ровно один документ, неизвестные поля запроса запрещены. `MAX_JSON_BODY_BYTES` по умолчанию 1 MiB. Исключение — multipart `/files`. Если тело не описано, не отправлять. `204` не декодировать как JSON. Игнорировать неизвестные поля **ответов**.
- Время — целое число миллисекунд Unix UTC, длительности `expires_in` и `Retry-After` — секунды. Исключения — [admin/audit](admin.md). `seq` и время хранить без потери точности (`int64`). `null`, отсутствие поля, `""` и `[]` различаются. В примерах `<...>` обозначает подстановку, а не валидный ключ или токен.
- Если отправляется `Origin`, он должен быть в `ALLOWED_ORIGINS`. Для cookie запросов браузера использовать `credentials: "include"` с доверенным same-site API; CORS не отменяет `SameSite=Strict`. Нативный клиент может не посылать Origin. Разрешённый preflight `OPTIONS` → `204`; заголовки `Authorization, Content-Type, X-Request-Id`, методы `GET, POST, PUT, PATCH, DELETE, OPTIONS`.
- `X-Request-Id` можно задать (`[A-Za-z0-9_-]{8,80}`), иначе сервер генерирует UUID. HTTP возвращает его в заголовке, ошибки приложения дублируют его в JSON. Корреляция WS отдельная. Не использовать секреты как ID.

## Ошибки HTTP

```json
{"error":{"code":"VALIDATION_ERROR","message":"request validation failed","request_id":"req-example-42","details":[{"field":"device","reason":"is required"}]}}
```

Ветвиться по статусу и `error.code`, не по тексту. `details` — необязательный массив нарушений. Неверный URL, метод, отказ upgrade и ошибки reverse proxy могут вернуть не JSON.

| HTTP | Код | Действие |
|---|---|---|
| 400 | `VALIDATION_ERROR` | Проверить типы, поля, форму запроса и query; валидация не `422` |
| 401 | `TOKEN_MISSING`, `TOKEN_INVALID`, `TOKEN_EXPIRED` | Проверить контекст, при истечении выполнить один refresh; не зацикливать |
| 403 | `ACCOUNT_BLOCKED`, `ACCESS_DENIED` | Проверить статус, права и Origin |
| 404 | `RESOURCE_NOT_FOUND` | Объект отсутствует или скрыт правилами доступа |
| 409 | `CONFLICT` или код конкретного маршрута | Перечитать состояние до повтора |
| 413 | `PAYLOAD_TOO_LARGE` | Уменьшить JSON; для файла отдельный код |
| 429 | `RATE_LIMITED` | Выдержать `Retry-After`; общий лимит по умолчанию 300 запросов/мин на IP, есть отдельные лимиты входа и регистрации |
| 500 / 503 | `INTERNAL_ERROR` / `SERVICE_UNAVAILABLE` | Сохранить `request_id`; не повторять вслепую операции создания или ротации |

## Служебные маршруты

- `GET /healthz` → `200 {"status":"ok"}`. Проверяет, что процесс отвечает, без обращения к БД.
- `GET /readyz` → `200 {"status":"ready"}`; при неуспешном ping PostgreSQL (тайм-аут 2 с) → `503 SERVICE_UNAVAILABLE`.
- `GET /metrics` → `200 text/plain; version=0.0.4; charset=utf-8` (Prometheus) только из `METRICS_ALLOWED_CIDRS`; иначе или при отключённых метриках `403 ACCESS_DENIED`. Для ручного доступа по роли есть `GET /admin/metrics`.
