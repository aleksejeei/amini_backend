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
│       └── security/           — Argon2id и JWT adapters
└── infrastructure/             — config, JSON logging, PostgreSQL, migrations, metrics
```

## Реализованный MVP scope

Реализованы все четыре этапа backend MVP:

1. identity/session/device foundation;
2. encrypted direct messaging и realtime delivery;
3. groups, membership boundaries, durable sync, notifications, privacy/retention;
4. admin/auditor lifecycle, audit verification, hardening, metrics, TLS profile, backup/restore и tests.

Backend не шифрует и не расшифровывает сообщения. Криптография выполняется клиентом. Сервер валидирует структуру envelope, хранит ciphertext и доставляет device-specific wrapped keys.

## Authentication flow

### Регистрация

1. Проверяются username/password/consent.
2. Пароль хешируется Argon2id.
3. Пользователь сохраняется с `policy_version` и `consent_at`.
4. Auto-login не выполняется.

### Login

1. Проверяется throttle по username+IP.
2. Unknown username и wrong password получают одинаковый `AUTH_INVALID_CREDENTIALS`; для unknown username выполняется dummy Argon2id comparison.
3. Login либо использует существующее активное устройство по `device_id`, либо атомарно создаёт новое устройство и session.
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
- минимум 2048 бит;
- SHA-256 fingerprint DER/SPKI.

Backend регистрирует, заменяет и отзывает ключи. Перед сохранением сообщения проверяется exact match набора wrapped keys активным устройствам всех активных участников; revoked device не получает новые envelopes. Если состав участников/устройств изменился, клиент получает `KEY_MISMATCH` и должен повторить отправку с тем же `client_msg_id`.

## Messaging model

Все чаты encrypted by default. Отдельного plaintext/secret-chat режима нет.

- direct chat детерминирован парой пользователей и не дублируется;
- group chat использует тот же per-message fan-out ключевой моделью;
- ключ каждого сообщения оборачивается отдельно для каждого активного устройства каждого активного участника;
- `client_msg_id` + `sender_device_id` обеспечивают идемпотентность;
- история отдаёт текущему устройству только его wrapped key;
- если ключа нет, возвращается metadata placeholder с `available=false`;
- membership boundary `visible_from_seq` скрывает старую историю от нового участника;
- исключённый участник не проходит membership authorization.

## Realtime и sync

WebSocket использует auth внутри соединения; JWT в query запрещён.

Realtime hub является in-memory и рассчитан на один backend instance. Для offline/durable recovery каждое realtime-событие сначала записывается в per-device `device_events`, затем доставляется online-устройству. `GET /sync?since_seq=` возвращает пропущенные события в порядке `sync_seq`.

В sync/realtime поток записываются:

- `message` и `message_sync`;
- `status_update`;
- `group_updated`;
- `key_changed` и `device_revoked`;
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
- Caddy compose profile обеспечивает HTTPS/WSS termination;
- backup script создаёт encrypted PostgreSQL custom dump;
- restore script восстанавливает только в новую isolated database.

## Масштабирование и post-MVP

Текущие in-memory компоненты — realtime hub и sliding-window rate limiters. Для horizontal scaling потребуется Redis/PostgreSQL-backed rate limiting и external realtime broker. WAL/PITR, attachments, Web Push, QR verification и key backup также вне MVP.
