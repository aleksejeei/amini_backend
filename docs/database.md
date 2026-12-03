# Схема данных PostgreSQL

Миграции находятся в `internal/infrastructure/postgres/migrations` и применяются автоматически при запуске backend. Таблица `schema_migrations` хранит список применённых миграций.

## users

Пользователи системы.

| Поле | Тип | Назначение |
|---|---|---|
| `id` | `TEXT PRIMARY KEY` | UUID пользователя. |
| `username` | `TEXT` | Имя пользователя. Уникальность обеспечивается индексом по `lower(username)`. |
| `password_hash` | `TEXT` | bcrypt-хеш пароля. Открытый пароль не сохраняется. |
| `display_name` | `TEXT` | Отображаемое имя. |
| `public_key` | `TEXT NULL` | Публичный ключ пользователя для будущего E2E-шифрования. |
| `public_key_updated_at` | `TIMESTAMPTZ NULL` | Время последнего обновления ключа. |
| `created_at` | `TIMESTAMPTZ` | Время регистрации. |
| `updated_at` | `TIMESTAMPTZ` | Время последнего обновления записи. |

## chats

Чаты. Поддерживаются типы `direct` и `group`.

| Поле | Тип | Назначение |
|---|---|---|
| `id` | `TEXT PRIMARY KEY` | UUID чата. |
| `type` | `TEXT` | `direct` или `group`. |
| `title` | `TEXT NULL` | Название группового чата. |
| `direct_key` | `TEXT NULL UNIQUE` | Канонический ключ пары пользователей для direct-чата. |
| `created_by` | `TEXT REFERENCES users` | Создатель чата. |
| `created_at` | `TIMESTAMPTZ` | Время создания. |

Для `direct` обязателен `direct_key`, а `title` отсутствует. Для `group` обязателен `title`, а `direct_key` отсутствует.

## chat_members

Участники чатов.

| Поле | Тип | Назначение |
|---|---|---|
| `chat_id` | `TEXT REFERENCES chats` | Чат. |
| `user_id` | `TEXT REFERENCES users` | Пользователь. |
| `role` | `TEXT` | `owner`, `admin` или `member`. |
| `joined_at` | `TIMESTAMPTZ` | Время добавления в чат. |
| `last_read_seq` | `BIGINT` | Последний прочитанный `seq` для read-up-to синхронизации. |

Первичный ключ: `(chat_id, user_id)`.

## chat_counters

Счётчики последовательности сообщений по чатам.

| Поле | Тип | Назначение |
|---|---|---|
| `chat_id` | `TEXT PRIMARY KEY REFERENCES chats` | Чат. |
| `last_seq` | `BIGINT` | Последний выделенный `seq` в чате. |

Счётчик обновляется в той же транзакции, что и вставка сообщения. Это даёт монотонную последовательность в пределах чата и безопасную incremental-синхронизацию.

## messages

Сообщения.

| Поле | Тип | Назначение |
|---|---|---|
| `id` | `TEXT PRIMARY KEY` | UUID сообщения. |
| `chat_id` | `TEXT REFERENCES chats` | Чат. |
| `sender_id` | `TEXT REFERENCES users` | Отправитель. |
| `client_message_id` | `TEXT NULL` | Идемпотентный клиентский идентификатор. |
| `seq` | `BIGINT` | Монотонная последовательность сообщения в чате. |
| `content_type` | `TEXT` | Тип содержимого, по умолчанию `text`. |
| `payload` | `TEXT` | Содержимое. Сейчас plaintext; после включения шифрования — opaque ciphertext/base64. |
| `encryption` | `JSONB` | Метаданные шифрования. По умолчанию `{"algorithm":"none"}`. |
| `created_at` | `TIMESTAMPTZ` | Время сохранения на сервере. |
| `edited_at` | `TIMESTAMPTZ NULL` | Зарезервировано для редактирования. |
| `deleted_at` | `TIMESTAMPTZ NULL` | Зарезервировано для удаления. |

Индексы:

- уникальный `(chat_id, seq)`;
- `(sender_id)`;
- уникальный `(chat_id, sender_id, client_message_id)` для непустых `client_message_id`.

`client_message_id` позволяет безопасно повторять отправку после обрыва соединения: повтор вернёт уже сохранённое сообщение с `created=false` и не создаст дубликат.

## message_recipients

Статусы сообщения для каждого получателя. Строка для отправителя не создаётся.

| Поле | Тип | Назначение |
|---|---|---|
| `message_id` | `TEXT REFERENCES messages` | Сообщение. |
| `user_id` | `TEXT REFERENCES users` | Получатель. |
| `status` | `TEXT` | `sent`, `delivered` или `read`. |
| `delivered_at` | `TIMESTAMPTZ NULL` | Время перехода в `delivered`. |
| `read_at` | `TIMESTAMPTZ NULL` | Время перехода в `read`. |
| `updated_at` | `TIMESTAMPTZ` | Время последнего обновления статуса. |

Первичный ключ: `(message_id, user_id)`.

Статус `read` имеет read-up-to семантику: при чтении сообщения с большим `seq` предыдущие сообщения в этом чате для того же пользователя также переводятся в `read`, а `chat_members.last_read_seq` обновляется.

## message_key_envelopes

Зарезервированная таблица для E2E-шифрования. Хранит ключ сообщения, зашифрованный отдельно для участника.

| Поле | Тип | Назначение |
|---|---|---|
| `message_id` | `TEXT REFERENCES messages` | Сообщение. |
| `user_id` | `TEXT REFERENCES users` | Участник, для которого зашифрован ключ. |
| `encrypted_key` | `TEXT` | Зашифрованный ключ сообщения. |
| `algorithm` | `TEXT` | Алгоритм обёртывания ключа. |
| `created_at` | `TIMESTAMPTZ` | Время сохранения. |

Первичный ключ: `(message_id, user_id)`.
