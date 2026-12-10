# Backup и restore

## Цели MVP

- RPO: не более 24 часов. Для этого production backup должен запускаться минимум раз в сутки.
- RTO: не более 4 часов при наличии доступного PostgreSQL и актуального backup.
- Retention локальных backup-файлов: 35 дней.
- WAL archiving и point-in-time recovery не входят в MVP и должны быть добавлены после него для меньшего RPO.

PostgreSQL backup содержит ciphertext сообщений, ключевые envelope, file metadata, метаданные пользователей и audit log. Поэтому файл обязательно шифруется даже при E2E-модели. Binary file blobs хранятся вне PostgreSQL в volume `amini-files` и должны резервироваться отдельным volume snapshot/filesystem backup в той же операционной процедуре.

## Создание backup

Скрипт работает с PostgreSQL из `docker-compose.yml` и использует `pg_dump` внутри контейнера, чтобы версия инструмента совпадала с версией сервера.

```bash
export BACKUP_PASSPHRASE='long-random-backup-passphrase'
make backup
```

Переменные:

- `BACKUP_DIR` — каталог backup, default `backups`;
- `POSTGRES_CONTAINER` — default `amini-postgres`;
- `POSTGRES_USER` — default `amini`;
- `POSTGRES_DB` — default `amini`;
- `BACKUP_RETENTION_DAYS` — default `35`.

Результат:

- `backups/amini-<timestamp>.dump.enc` — encrypted custom-format PostgreSQL dump;
- `backups/amini-<timestamp>.dump.enc.sha256` — checksum.

`BACKUP_PASSPHRASE` не должен сохраняться в репозитории, `.env`, логах или shell history. В production passphrase должен храниться в secrets manager и инжектироваться только в backup job.

## Restore drill

Restore всегда выполняется в новую изолированную БД. Скрипт отказывается перезаписывать `amini` и отказывается использовать уже существующую target database.

```bash
export BACKUP_PASSPHRASE='long-random-backup-passphrase'
./scripts/restore.sh backups/amini-20250101T000000Z.dump.enc amini_restore_test
```

После restore выполнить checklist:

1. Запустить отдельный backend instance против restore database, а не production.
2. Проверить `GET /healthz` и `GET /readyz`.
3. Проверить, что миграции не изменили восстановленную схему неожиданным образом; при несовместимой версии использовать backend той же версии, что и backup.
4. Войти тестовым пользователем или проверить наличие пользователя без раскрытия секретов.
5. Проверить `GET /audit/verify` admin/auditor-пользователем: hash chain должен быть valid.
6. Проверить выборку чатов/истории для тестового encrypted fixture: сервер должен возвращать только ciphertext/envelope metadata.
7. Удалить restore database после проверки:

```bash
docker exec amini-postgres dropdb -U amini amini_restore_test
```

## Production restore

При реальном инциденте:

1. Остановить запись в production backend.
2. Создать isolated restore database через `scripts/restore.sh`.
3. Проверить restore checklist.
4. Переименовать/переключить БД только после отдельного операционного решения; автоматическое destructive overwrite в MVP не поддерживается.
5. После переключения проверить `/readyz`, вход, refresh, историю и audit verification.

## Audit hooks

После успешного backup/restore скрипты best-effort записывают `backup.created` или `backup.restore_completed` в audit log через backend CLI внутри контейнера `amini-backend`. Hook не содержит passphrase и не должен прерывать backup/restore при временной недоступности backend. Для отключения используйте `AUDIT_HOOKS=false`.

## Ограничения MVP

- Нет automated offsite replication.
- Нет WAL/PITR.
- Нет automated periodic backup scheduler в compose; запускать через cron/systemd/external job.
- Нет automatic overwrite production database.
- Нет integrated backup encrypted file blobs из `amini-files`; без отдельного volume backup восстановленная БД будет содержать metadata файлов, но сами blobs будут недоступны.
