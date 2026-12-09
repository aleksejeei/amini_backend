# Архитектура backend Amini

## Общая модель

Amini backend — модульный монолит на Go с PostgreSQL и чистой гексагональной архитектурой. Зависимости направлены внутрь, к `domain`; infrastructure и adapters не должны становиться источником бизнес-правил.

```text
cmd/app/main.go                 — composition root
internal/
├── domain/                     — сущности, ошибки, порты
├── application/                — use cases и бизнес-правила
├── adapters/
│   ├── inbound/
│   │   ├── httpapi/            — REST API, middleware, error contract
│   │   ├── origin/             — Origin allowlist policy
│   │   └── websocket/          — WebSocket auth, realtime delivery, presence
│   └── outbound/
│       ├── postgresstore/      — PostgreSQL-репозитории и транзакции
│       └── security/           — Argon2id и JWT adapters
└── infrastructure/             — config, logging, PostgreSQL, migrations
```

## Текущий этап реализации

Реализованы этапы 1–2: identity/session/device foundation и encrypted direct messaging. Реализация включает direct chats, ciphertext-only message pipeline, exact-match per-device key envelopes, идемпотентность, history cursor pagination, WebSocket auth inside connection, realtime delivery, acknowledgements, read-up-to и presence. Group chats, durable sync stream, notifications, export/delete и retention остаются следующим этапом.

## Authentication flow

### Регистрация

1. HTTP handler принимает username/password/consent.
2. Application service валидирует политику username/password и обязательное согласие.
3. Пароль хешируется Argon2id.
4. Пользователь сохраняется с `policy_version` и `consent_at`.
5. Auto-login не выполняется.

### Login

1. Проверяется throttle по паре username+IP.
2. Unknown username и wrong password проходят одинаковый внешний путь `AUTH_INVALID_CREDENTIALS`; для unknown username выполняется dummy Argon2id comparison.
3. Login либо проверяет существующее активное устройство по `device_id`, либо атомарно создаёт новое устройство и первую session.
4. Сервер создаёт:
   - access JWT на 15 минут с `sub`, `sid`, `did`, `jti`;
   - opaque refresh token минимум 256 бит.
5. Refresh token возвращается только в HttpOnly cookie с path `/auth/refresh`; в БД сохраняется только SHA-256 hash.

### Refresh

1. Handler читает refresh-cookie.
2. PostgreSQL transaction блокирует presented token row.
3. Если token уже использован, вся session family отзывается, возвращается `TOKEN_REUSED`.
4. Иначе presented token помечается used, создаётся новый refresh token и новый access JWT.

### Logout и password change

- logout отзывает текущую session и все refresh tokens этой session;
- смена пароля отзывает все sessions пользователя;
- отзыв устройства отзывает все sessions этого устройства.

## Devices and keys

Каждое устройство имеет собственный RSA public key:

- SPKI Base64;
- алгоритм `RSA-OAEP-SHA-256`;
- минимум 2048 бит;
- SHA-256 fingerprint DER-представления SPKI.

Backend регистрирует, заменяет и отзывает ключи. Перед сохранением сообщения проверяется exact match набора wrapped keys активным устройствам всех участников; revoked device не получает новые envelopes.

## Audit log

Audit log является append-only:

- UPDATE и DELETE запрещены trigger'ами;
- записи образуют hash chain через `previous_hash` и `entry_hash`;
- запись сериализуется transaction-level advisory lock;
- в metadata нельзя помещать пароли, токены, ключи, plaintext или ciphertext.

На этапе 1 фиксируются регистрация, login success/failure, rate-limit блокировки, refresh/reuse, logout, password change и device security events.

## Ошибки и request id

Все ответы проходят через единый middleware chain:

- каждый ответ получает `X-Request-Id`;
- ошибки содержат `error.code`, `error.message`, `error.request_id`;
- validation errors используют HTTP 422 и `details[].field`/`details[].reason`;
- auth/token errors используют нормализованные коды из MVP-ТЗ;
- ответы API имеют `Cache-Control: no-store` и базовые security headers.

## Масштабирование

Текущая identity foundation не хранит in-memory состояние сессий: access validation проверяет session в PostgreSQL. Registration rate limiting пока in-memory и рассчитан на один экземпляр backend. Для горизонтального масштабирования его следует перенести в PostgreSQL/Redis.

WebSocket реализован поверх одного процесса через in-memory hub. Он подходит для MVP/single instance; для горизонтального масштабирования потребуется broker и durable sync stream следующего этапа.
