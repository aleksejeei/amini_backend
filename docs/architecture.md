# Архитектура backend Amini

## Общая модель

Amini backend — модульный монолит на Go с PostgreSQL и чистой гексагональной архитектурой. Зависимости направлены внутрь, к `domain`.

```text
cmd/app/main.go                 — composition root, wiring, graceful shutdown, retention worker
internal/
├── domain/                     — сущности, ошибки, порты
├── application/                — use cases и бизнес-правила
├── adapters/
│   ├── inbound/
│   │   ├── httpapi/            — REST API, middleware, error contract, admin/privacy routes
│   │   ├── origin/             — Origin allowlist policy
│   │   └── websocket/          — WebSocket auth, realtime delivery, presence
│   └── outbound/
│       ├── postgresstore/      — PostgreSQL repositories, transactions, audit/sync/privacy/retention
│       ├── filestorage/        — atomic local storage encrypted file blobs
│       ├── webpush/            — RFC 8291/8292 Web Push sender
│       └── security/           — Argon2id и JWT adapters
└── infrastructure/             — config, JSON logging, PostgreSQL, migrations, metrics
```

## Реализованный MVP scope

Реализован backend contract v1.1: identity/session/device foundation, encrypted direct/group messaging, realtime delivery и durable sync, encrypted files, neutral Web Push, key backups, privacy/retention, admin/audit и operational hardening.

Backend не шифрует и не расшифровывает сообщения. Криптография выполняется клиентом. Сервер валидирует структуру envelope, хранит ciphertext и доставляет device-specific wrapped keys.

## Authentication flow

### Регистрация

1. Проверяются username/password/consent.
2. Пароль хешируется Argon2id.
3. Пользователь сохраняется с `policy_version` и `consent_at`.
4. Auto-login не выполняется.

### Login

1. Проверяется throttle по username+IP.
2. Unknown username и wrong password получают одинаковый `INVALID_CREDENTIALS`; для unknown username выполняется dummy Argon2id comparison.
3. Login либо использует существующее активное устройство текущего аккаунта по `device_id`, либо атомарно создаёт новое устройство и session. [Один телефон может хранить разные привязки](routes/auth.md); logout не освобождает слот устройства.
4. Access JWT содержит `sub`, `sid`, `did`, `jti` и живёт не более 15 минут.
5. Refresh token является opaque random token, возвращается только в HttpOnly cookie и хранится в БД как SHA-256 hash.

### Refresh/revocation

- refresh rotation выполняется в транзакции;
- повторное использование presented token отзывает всю session family;
- logout отзывает текущую session и закрывает WebSocket устройства;
- password change отзывает все sessions пользователя и отключает его realtime connections;
- device revocation отзывает sessions устройства и отключает устройство.

Access-token middleware дополнительно проверяет актуальное состояние user/session/device в PostgreSQL, поэтому revoked session не принимается даже если JWT ещё не истёк.

## Devices and keys

Каждое устройство имеет собственный RSA public key:

- SPKI Base64;
- алгоритм `RSA-OAEP-SHA-256`;
- только 2048 или 3072 бита;
- SHA-256 fingerprint DER/SPKI.

Backend регистрирует, заменяет и отзывает ключи. В транзакции сохранения блокируются строки чата, участников и устройств. Набор ID в `keys` должен точно совпадать с неотозванными устройствами с ключом у всех текущих участников. Сервер не проверяет, каким ключом на самом деле зашифрован конверт. [Профиль E2EE и проверка доверия](encryption.md) реализуются клиентами.

При изменении набора устройств возможен `KEY_MISMATCH`. Конфликт состава участников и повтор с изменённым содержимым в WS отображаются как `MESSAGE_REJECTED`. При неопределённом исходе отправки нельзя заново шифровать сообщение под тем же ID: [правила повторов](websocket.md).

## Messaging model

Все чаты encrypted by default. Отдельного plaintext/secret-chat режима нет.

- direct chat детерминирован парой пользователей и не дублируется;
- group chat использует тот же per-message fan-out ключевой моделью;
- ключ каждого сообщения оборачивается отдельно для каждого активного устройства каждого активного участника;
- `client_msg_id` + `sender_device_id` обеспечивают идемпотентность;
- история отдаёт текущему устройству только его wrapped key;
- отдельный [API восстановления](routes/recovery.md) читает конверты своего устройства с резервной копией, в том числе отозванного, и атомарно добавляет конверты для текущего активного устройства без событий и изменения статусов. Пароль, расшифровка копии и проверка GCM остаются на стороне клиента;
- если ключа нет, возвращается metadata placeholder с `available=false`;
- membership boundary `visible_from_seq` скрывает старую историю от нового участника;
- исключённый участник не проходит membership authorization.

## Realtime и sync

WebSocket использует auth внутри соединения; JWT в query запрещён.

Realtime hub является in-memory и рассчитан на один backend instance. Для offline recovery перечисленные далее события записываются в per-device `device_events`, затем доставляются online-устройству. Прямые ответы (`message_saved`, `auth_ok` и др.) и presence не входят в журнал. `GET /sync?since_seq=` возвращает пропущенные события в порядке глобального `seq`; у конкретного устройства значения могут быть разреженными. Выделение глобального `seq` сериализуется transaction-scoped advisory lock, поэтому порядок выданных значений соответствует порядку commit; rollback может оставлять допустимые gaps.

В sync/realtime поток записываются:

- `message` и `message_sync`;
- `status_update`;
- `group_updated`;
- `device_event` для key registration/rotation/revocation;
- `unread_update`;
- neutral `notification` без plaintext/ciphertext/keys.

Realtime hub не является horizontally scalable. Для нескольких backend instances потребуется broker/outbox dispatcher.

## Admin и audit

Роли пользователей: `user`, `admin`, `auditor`.

- admin управляет block/unblock/delete пользователей;
- auditor имеет read-only доступ к audit API;
- admin также может читать audit;
- доступ и изменения журналируются.

Audit log append-only:

- UPDATE/DELETE запрещены trigger'ами;
- записи связаны `previous_hash`/`entry_hash`;
- запись сериализуется advisory lock;
- `GET /audit/verify` пересчитывает chain;
- в audit нельзя записывать пароли, password hashes, tokens, private keys, plaintext/ciphertext.

## Security middleware

HTTP pipeline включает:

- `X-Request-Id` и normalized error contract;
- security headers и `Cache-Control: no-store`;
- strict CORS/Origin allowlist без wildcard;
- strict JSON decoding и body size limit;
- общий per-IP HTTP rate limit;
- registration и login throttling;
- panic recovery без раскрытия internals;
- JSON structured logs без secret values.

Production config validation отклоняет слабый/default JWT secret, неявный `DATABASE_URL`, пустой `ALLOWED_ORIGINS`, insecure cookie и открытые metrics CIDR.

## Privacy и retention

- `GET /me/export` возвращает machine-readable JSON пользователя, устройств, чатов и отправленных encrypted messages;
- `DELETE /me` анонимизирует username, очищает password hash, отзывает devices/sessions и создаёт deletion request;
- purge device keys/key envelopes выполняется через 30 дней;
- retention worker удаляет старые messages, device events и expired sessions/refresh tokens;
- audit log не удаляется retention worker в MVP, чтобы не нарушать append-only модель.

## Operations

- `/healthz` — процесс жив;
- `/readyz` — PostgreSQL доступен;
- `/metrics` — Prometheus text format, только internal CIDRs;
- backend публикуется на `127.0.0.1:8000`; HTTPS/WSS termination выполняет внешний reverse proxy;
- backup script создаёт encrypted PostgreSQL custom dump;
- restore script восстанавливает только в новую isolated database.

## Масштабирование и post-MVP

Текущие in-memory компоненты — realtime hub и sliding-window rate limiters. Для horizontal scaling потребуется Redis/PostgreSQL-backed rate limiting и external realtime broker. WAL/PITR и QR verification вне текущего scope.
