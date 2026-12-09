# Техническое задание Amini MVP

## 1. Назначение документа

Документ фиксирует итоговый объём MVP backend-мессенджера Amini. Он объединяет требования двух исходных вариантов ТЗ из директории `d/` и является основным контрактным источником для реализации.

При противоречии с предварительными DOCX-документами приоритет имеет настоящий документ.

## 2. Границы MVP

### 2.1. Реализуется в этом репозитории

В репозитории реализуется только backend на Go:

- модульный монолит с чистой гексагональной архитектурой;
- PostgreSQL как основное хранилище;
- REST API и WebSocket API;
- регистрация, аутентификация, сессии и устройства;
- личные и групповые чаты;
- хранение и доставка end-to-end encrypted сообщений;
- per-device синхронизация, статусы и presence;
- аудит безопасности;
- экспорт/удаление данных пользователя;
- retention cleanup, backup hooks, health endpoints и эксплуатационная конфигурация.

### 2.2. Не реализуется в MVP

Следующие возможности сознательно выносятся за пределы MVP:

- файловые вложения и файловое хранилище;
- Web Push/VAPID;
- frontend/UI, browser client, клиентская криптография, IndexedDB и локальный индекс поиска;
- forward secrecy;
- обязательные ECDSA-подписи сообщений;
- QR/device-to-device перенос ключей;
- encrypted key backup и восстановление старой истории на новом устройстве;
- микросервисы и внешний message broker;
- WAL/PITR backup с RPO 15 минут;
- сертифицированные СКЗИ и организационное оформление 152-ФЗ со стороны заказчика.

## 3. Основные принципы безопасности

1. Сервер не хранит plaintext сообщений.
2. Сервер не шифрует и не расшифровывает пользовательские сообщения: криптография выполняется только клиентом.
3. Сервер хранит только ciphertext, IV, wrapped keys и технические метаданные.
4. В API нет plaintext compatibility mode и legacy-полей.
5. bcrypt не используется. Для паролей применяется только Argon2id.
6. Refresh token никогда не возвращается в JSON и хранится в БД только в виде SHA-256-хеша.
7. JWT никогда не передаётся в URL, включая WebSocket.
8. Администратор не имеет доступа к содержимому сообщений.
9. Собирается минимальный объём персональных данных: только `username` и технические метаданные.

## 4. Модель чатов и шифрования

Все чаты в MVP являются зашифрованными по умолчанию. Отдельных «обычных» незашифрованных чатов нет. Отдельного типа `secret chat` в Telegram-смысле также нет.

### 4.1. Личные чаты

- Сообщение шифруется на клиенте ключом сообщения.
- Ключ сообщения отдельно оборачивается для каждого активного устройства каждого участника.
- Backend хранит ciphertext, IV и wrapped keys.

### 4.2. Групповые чаты

- Групповые сообщения шифруются тем же per-message ключом.
- Для MVP используется fan-out: ключ каждого сообщения оборачивается для всех активных устройств всех активных участников.
- Group key epochs в MVP не используются.
- Новый участник не получает ключи старых сообщений.
- Исключённый участник не получает ключи новых сообщений.

### 4.3. Новое устройство

Новое устройство получает только новые сообщения. Старая история недоступна, если для этого устройства отсутствует wrapped key. Это осознанное ограничение MVP.

## 5. Роли пользователей

- `user` — обычный пользователь;
- `admin` — административные операции над пользователями без доступа к содержимому сообщений;
- `auditor` — чтение audit log и эксплуатационных метрик без права изменения.

Права ролей детализируются на этапе реализации административных endpoint'ов.

## 6. Идентификация и пароли

### 6.1. Username

- длина: 3–50 символов;
- допустимые символы: латинские буквы, цифры, `_`, `-`, `.`;
- минимум одна латинская буква;
- регистрация и поиск уникальности выполняются без учёта регистра;
- исходный регистр username сохраняется для отображения.

### 6.2. Password

- длина: 12–128 Unicode-символов;
- минимум 3 категории из 4:
  - строчные буквы;
  - заглавные буквы;
  - цифры;
  - специальные символы;
- пароль не должен совпадать с username без учёта регистра;
- запрещаются простые последовательности и распространённые пароли из configurable denylist;
- bcrypt запрещён.

### 6.3. Argon2id

Рекомендуемые параметры по умолчанию:

- memory: 64 MiB;
- iterations: 3;
- parallelism: 2;
- salt: 16 bytes;
- key length: 32 bytes.

Параметры должны быть configurable через переменные окружения.

### 6.4. Consent

Регистрация возможна только при `consent.accepted=true`. Сервер сохраняет:

- `policy_version`;
- `consent_at`.

Регистрация не выполняет auto-login. После регистрации клиент вызывает `/login`.

Не более 10 регистраций в час с одного IP.

## 7. Сессии и токены

### 7.1. Access token

- формат: JWT;
- TTL: 15 минут;
- claims: `sub`, `did`, `sid`, `jti`, `iat`, `exp`;
- токен передаётся в `Authorization: Bearer ...` или внутри WebSocket `auth`/`reauth` события.

### 7.2. Refresh token

- opaque random token длиной не менее 256 бит;
- в БД хранится только SHA-256 hash;
- передаётся только в cookie:
  - `HttpOnly`;
  - `Secure` в production;
  - `SameSite=Strict`;
  - `Path=/auth/refresh`;
- refresh token никогда не возвращается в JSON;
- при каждом `/auth/refresh` выполняется rotation;
- повторное использование старого refresh token приводит к `TOKEN_REUSED` и отзыву всей session family.

### 7.3. Session expiry

Консервативные значения MVP:

- idle expiry: 8 часов;
- absolute expiry: 12 часов.

Значения configurable, но не должны увеличиваться без отдельного решения заказчика.

### 7.4. Отзыв сессий

- `logout` отзывает текущую session;
- смена пароля отзывает все сессии пользователя;
- удаление/отзыв устройства отзывает все сессии устройства;
- блокировка пользователя отзывает все сессии пользователя.

### 7.5. Защита входа

- неизвестный username и неверный пароль возвращают одинаковый `401 AUTH_INVALID_CREDENTIALS`;
- время ответа выравнивается dummy Argon2id verification;
- после 5 неуспешных попыток за 15 минут для пары username+IP применяется блокировка на 15 минут;
- при блокировке возвращается `429 RATE_LIMITED` и `Retry-After`.

## 8. Устройства и ключи

- не более 5 активных устройств на пользователя;
- каждое устройство имеет собственный публичный ключ;
- алгоритм ключа MVP: `RSA-OAEP-SHA-256`;
- публичный ключ хранится как SPKI Base64 и SHA-256 fingerprint;
- login может использовать существующее устройство по `device_id` или создать новое устройство;
- создание/проверка устройства и создание session выполняются атомарно;
- новые устройства создаются только через `/login`; `POST /devices` не создаёт отдельное устройство, а заменяет ключ текущего session-bound устройства;
- замена ключа разрешена только владельцу с действующей session;
- замена, регистрация и отзыв ключа пишутся в audit log;
- удаление/отзыв устройства отзывает его session и исключает устройство из будущих key envelopes.

## 9. WebSocket

- endpoint: `GET /ws`;
- JWT никогда не передаётся в query string;
- после upgrade клиент в течение `WS_AUTH_TIMEOUT` отправляет `auth` событие с access token;
- default `WS_AUTH_TIMEOUT`: 5 секунд;
- до `auth_ok` все остальные события отклоняются;
- недействительный токен закрывает соединение кодом `4401`;
- за 60 секунд до истечения access token сервер отправляет `token_expiring`;
- клиент вызывает `/auth/refresh` и отправляет `reauth` с новым access token;
- Origin проверяется по allowlist;
- ping/pong выполняется каждые 30 секунд;
- offline presence применяется с задержкой 10 секунд против «мерцания».

## 10. Сообщения

### 10.1. Типы и алгоритмы

- в MVP поддерживается только `type="text"`;
- `file` и другие типы отклоняются как unsupported;
- message encryption: AES-256-GCM;
- IV: уникальный 96-bit IV на каждое сообщение;
- key wrapping: RSA-OAEP-SHA-256;
- RSA key size: 2048+ бит;
- в AES-GCM additional data клиент включает `chat_id`, `client_msg_id`, `sender_device_id`.

### 10.2. Структура сообщения

Серверная модель содержит:

- `id`;
- `chat_id`;
- `sender_id`;
- `sender_device_id`;
- `client_msg_id`;
- `chat_seq`;
- `type`;
- `ciphertext`;
- `iv`;
- `keys[]`;
- `mentions[]`;
- `created_at`.

Поля `payload` и legacy `seq` не используются во внешнем контракте.

### 10.3. Идемпотентность и ограничения

- `client_msg_id` обязателен и является UUID;
- уникальность: `(sender_device_id, client_msg_id)`;
- повторная отправка с тем же `client_msg_id` не создаёт дубликат;
- сервер присваивает `id`, `created_at` и monotonically increasing `chat_seq`;
- лимит plaintext: 4000 символов до шифрования — клиентское правило;
- серверный transport limit: encrypted envelope не более 16 KiB;
- не более 30 сообщений в минуту на пользователя;
- key envelopes должны точно соответствовать актуальному набору активных устройств участников, иначе возвращается `422 KEY_MISMATCH`.

### 10.4. Mentions

`mentions[]` допускается как открытое metadata-поле только для приоритетных уведомлений. Это осознанное компромиссное допущение. Само содержимое сообщения остаётся зашифрованным.

## 11. История, синхронизация и поиск

### 11.1. История

- pagination: keyset/cursor;
- default limit: 50;
- max limit: 200;
- порядок: хронологический;
- для текущего устройства возвращается только envelope этого устройства;
- если envelope отсутствует, возвращается metadata placeholder без ciphertext keys, чтобы клиент мог отобразить «Сообщение недоступно на этом устройстве».

### 11.2. Per-device sync

Для каждого устройства поддерживается отдельный sync stream:

- `device_events` содержит события конкретного устройства;
- у каждого устройства monotonically increasing `sync_seq`;
- `auth_ok` возвращает `last_sync_seq`;
- `GET /sync?since_seq=N` возвращает пропущенные события текущего устройства;
- события sync stream хранятся ограниченный retention period;
- полная история восстанавливается через history endpoint.

### 11.3. Поиск сообщений

Серверного полнотекстового поиска по содержимому сообщений нет. Это невозможно без нарушения E2E-модели.

Backend:

- не строит full-text index по ciphertext;
- не принимает plaintext-запросы для поиска по содержимому;
- не реализует blind index в MVP;
- поддерживает только фильтрацию истории по техническим метаданным: чат, отправитель, диапазон дат и тип сообщения.

Полнотекстовый поиск является клиентской функцией после расшифровки и построения локального индекса на устройстве.

### 11.4. Поиск пользователей

Поиск пользователей выполняется по префиксу `username` через `GET /users?q=&limit=&cursor=`.

## 12. Группы

- максимум 50 участников;
- роли: `owner`, `admin`, `member`;
- owner/admin управляют составом;
- новый участник не видит историю до `visible_from_seq`;
- исключённый участник не проходит membership authorization и не получает новые события;
- повторное добавление участника открывает видимость только с новой границы;
- изменение состава генерирует `group_updated`.

## 13. API

### 13.1. Общий формат

- чистый non-legacy API;
- JSON field names: `snake_case`;
- время: RFC3339 UTC;
- UUID: строки;
- пагинация: `items` + `next_cursor`;
- каждый ответ содержит `X-Request-Id`;
- тело ошибки содержит `request_id`;
- validation errors: HTTP 422 `VALIDATION_ERROR` с `details[].field` и `details[].reason`.

### 13.2. Основные endpoint'ы

Authentication и пользователи:

- `POST /register`
- `POST /login`
- `POST /auth/refresh`
- `POST /logout`
- `POST /auth/change-password`
- `GET /users?q=&limit=&cursor=`
- `GET /users/{id}/keys`

Устройства:

- `POST /devices`
- `GET /devices`
- `DELETE /devices/{id}`

Чаты и сообщения:

- `POST /chats`
- `GET /chats`
- `GET /chats/{id}`
- `POST /chats/{id}/members`
- `DELETE /chats/{id}/members/{user_id}`
- `PATCH /chats/{id}/members/{user_id}`
- `GET /history?to=<user_id>` или `GET /history?chat_id=<id>`
- `POST /chats/{id}/messages`
- `GET /sync?since_seq=`

Права данных и администрирование:

- `GET /me/export`
- `DELETE /me`
- admin/auditor routes для пользователей и audit log

WebSocket и health:

- `GET /ws`
- `GET /healthz`
- `GET /readyz`
- `/metrics` только для внутренней сети

### 13.3. Ошибки

Нормализованные коды ошибок:

- `BAD_REQUEST`
- `AUTH_INVALID_CREDENTIALS`
- `TOKEN_EXPIRED`
- `TOKEN_INVALID`
- `TOKEN_REUSED`
- `ACCESS_DENIED`
- `RESOURCE_NOT_FOUND`
- `CONFLICT`
- `VALIDATION_ERROR`
- `RATE_LIMITED`
- `KEY_MISMATCH`
- `PAYLOAD_TOO_LARGE`
- `UNSUPPORTED_MEDIA_TYPE`
- `SERVICE_UNAVAILABLE`
- `INTERNAL_ERROR`

Ответ ошибки не раскрывает stack traces, SQL, секреты или внутренние детали инфраструктуры.

## 14. Персональные данные, экспорт и удаление

- собирается только username и необходимые технические метаданные;
- email, телефон и ФИО не запрашиваются;
- согласие на обработку ПДн обязательно;
- `GET /me/export` возвращает machine-readable JSON с данными пользователя, устройствами, метаданными и зашифрованными сообщениями;
- `DELETE /me` блокирует учётную запись, отзывает sessions/devices и запускает purge workflow.

При удалении:

- username анонимизируется;
- device keys и key envelopes пользователя удаляются;
- sessions удаляются;
- ciphertext сообщений может остаться, но становится нечитаемым для удалённого пользователя;
- окончательное удаление выполняется в течение configurable срока до 30 дней.

## 15. Retention

Значения по умолчанию:

- сообщения: 365 дней;
- device sync events: 30 дней;
- expired sessions/refresh tokens: 30 дней после истечения;
- audit log: 12 месяцев;
- technical logs: 30 дней;
- backups: 35 дней;
- deletion purge: до 30 дней.

Все значения должны быть configurable.

## 16. Audit log

Audit log является append-only и hash-chained.

Фиксируются как минимум:

- регистрация;
- успешный и неуспешный вход;
- rate-limit блокировки;
- выпуск/rotation/отзыв refresh token;
- refresh token reuse;
- logout;
- смена пароля;
- регистрация/замена/отзыв device keys;
- добавление/удаление устройств;
- создание и изменение чатов;
- изменение ролей и состава групп;
- export/delete requests;
- admin actions;
- 401/403 security-relevant события.

В audit log запрещено записывать:

- пароли;
- password hashes;
- access/refresh tokens;
- private keys;
- plaintext сообщений;
- ciphertext сообщений;
- secret-bearing URLs.

## 17. Эксплуатация

- deployment: Docker Compose;
- reverse proxy/TLS termination;
- PostgreSQL в отдельном контейнере/volume;
- structured logs без секретов;
- Prometheus-compatible metrics endpoint;
- health endpoints `/healthz` и `/readyz`;
- ежедневный encrypted backup с RPO до 24 часов;
- restore procedure должна быть задокументирована и проверена.

Основные переменные окружения:

- `APP_ENV`
- `HTTP_ADDR`
- `DATABASE_URL`
- `JWT_SECRET`
- `ACCESS_TTL`
- `SESSION_IDLE_TTL`
- `SESSION_ABSOLUTE_TTL`
- `ARGON2_MEMORY_KIB`
- `ARGON2_ITERATIONS`
- `ARGON2_PARALLELISM`
- `PASSWORD_DENYLIST`
- `COOKIE_SECURE`
- `ALLOWED_ORIGINS`
- `REGISTRATION_RATE_LIMIT`
- `WS_AUTH_TIMEOUT`
- `RETENTION_DAYS`
- `MAX_MESSAGE_CHARS`

## 18. Критерии готовности MVP

MVP считается готовым, если:

1. Все endpoint'ы соответствуют этому документу.
2. В БД и API отсутствуют bcrypt, legacy aliases и plaintext compatibility mode.
3. Сообщения хранятся только как ciphertext.
4. Refresh token reuse приводит к отзыву session family.
5. Revoked device не получает новые key envelopes.
6. Новый участник группы не видит старую историю, а исключённый — новую.
7. Audit log append-only и hash-chained.
8. Export/delete и retention cleanup работают.
9. Проект собирается и проходит статический анализ.
10. Smoke-сценарии register/login/refresh/logout, encrypted message flow, group fan-out и sync выполняются успешно.
