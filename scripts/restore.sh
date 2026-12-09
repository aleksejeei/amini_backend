#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat >&2 <<'USAGE'
Usage: BACKUP_PASSPHRASE=... ./scripts/restore.sh <backup.dump.enc> [restore_database_name]

Restores into a newly created isolated database. The script refuses to use an
existing database and never overwrites the production database.
USAGE
}

if (($# < 1 || $# > 2)); then
  usage
  exit 2
fi

BACKUP_FILE="$1"
POSTGRES_CONTAINER="${POSTGRES_CONTAINER:-amini-postgres}"
POSTGRES_USER="${POSTGRES_USER:-amini}"
RESTORE_DB="${2:-amini_restore_$(date -u +%Y%m%dT%H%M%SZ)}"

if [[ -z "${BACKUP_PASSPHRASE:-}" ]]; then
  echo "BACKUP_PASSPHRASE is required" >&2
  exit 2
fi
if [[ ! -f "$BACKUP_FILE" ]]; then
  echo "backup file does not exist: $BACKUP_FILE" >&2
  exit 2
fi
if [[ "$RESTORE_DB" == "amini" ]]; then
  echo "refusing to restore over the production database name 'amini'" >&2
  exit 2
fi
if ! [[ "$RESTORE_DB" =~ ^[a-zA-Z_][a-zA-Z0-9_]{0,62}$ ]]; then
  echo "restore database name is invalid; use letters, digits and underscores only" >&2
  exit 2
fi
if ! command -v docker >/dev/null 2>&1; then
  echo "docker is required for restore.sh" >&2
  exit 2
fi
if ! command -v openssl >/dev/null 2>&1; then
  echo "openssl is required for restore.sh" >&2
  exit 2
fi

if [[ -f "${BACKUP_FILE}.sha256" ]]; then
  (cd "$(dirname "$BACKUP_FILE")" && sha256sum --check "$(basename "$BACKUP_FILE").sha256")
fi

tmpdir="$(mktemp -d)"
trap 'rm -rf "$tmpdir"; docker exec "$POSTGRES_CONTAINER" rm -f "/tmp/amini-restore.dump" >/dev/null 2>&1 || true' EXIT
plain="$tmpdir/restore.dump"
container_path="/tmp/amini-restore.dump"

openssl enc -d -aes-256-cbc -pbkdf2 -iter 600000 \
  -in "$BACKUP_FILE" \
  -out "$plain" \
  -pass env:BACKUP_PASSPHRASE

record_audit_hook() {
  if [[ "${AUDIT_HOOKS:-true}" != "true" ]]; then
    return 0
  fi
  if docker ps --filter 'name=^/amini-backend$' --format '{{.Names}}' 2>/dev/null | grep -q .; then
    docker exec amini-backend amini-server audit-event -type backup.restore_completed -object-type backup -object-id "$RESTORE_DB" -result success -metadata-json '{"source":"scripts/restore.sh"}' >/dev/null 2>&1 || echo "warning: restore audit hook failed" >&2
  fi
}

exists="$(docker exec "$POSTGRES_CONTAINER" psql -U "$POSTGRES_USER" -d postgres -Atc "SELECT 1 FROM pg_database WHERE datname = '$RESTORE_DB'")"
if [[ "$exists" == "1" ]]; then
  echo "restore database already exists: $RESTORE_DB" >&2
  exit 2
fi

docker exec "$POSTGRES_CONTAINER" createdb -U "$POSTGRES_USER" "$RESTORE_DB"
docker cp "$plain" "$POSTGRES_CONTAINER:$container_path"
docker exec "$POSTGRES_CONTAINER" pg_restore \
  -U "$POSTGRES_USER" \
  -d "$RESTORE_DB" \
  --no-owner \
  --no-privileges \
  "$container_path"
docker exec "$POSTGRES_CONTAINER" rm -f "$container_path"

record_audit_hook
printf 'restore_database=%s\n' "$RESTORE_DB"
printf '%s\n' "next: point a disposable backend instance at this database and verify /readyz plus representative API smoke checks"
