#!/usr/bin/env bash
set -euo pipefail

BACKUP_DIR="${BACKUP_DIR:-backups}"
POSTGRES_CONTAINER="${POSTGRES_CONTAINER:-amini-postgres}"
POSTGRES_USER="${POSTGRES_USER:-amini}"
POSTGRES_DB="${POSTGRES_DB:-amini}"
RETENTION_DAYS="${BACKUP_RETENTION_DAYS:-35}"

if [[ -z "${BACKUP_PASSPHRASE:-}" ]]; then
  echo "BACKUP_PASSPHRASE is required" >&2
  exit 2
fi
if ! command -v docker >/dev/null 2>&1; then
  echo "docker is required for backup.sh" >&2
  exit 2
fi
if ! command -v openssl >/dev/null 2>&1; then
  echo "openssl is required for backup.sh" >&2
  exit 2
fi
if ! [[ "$RETENTION_DAYS" =~ ^[0-9]+$ ]] || (( RETENTION_DAYS < 1 )); then
  echo "BACKUP_RETENTION_DAYS must be a positive integer" >&2
  exit 2
fi

record_audit_hook() {
  if [[ "${AUDIT_HOOKS:-true}" != "true" ]]; then
    return 0
  fi
  if docker ps --filter 'name=^/amini-backend$' --format '{{.Names}}' 2>/dev/null | grep -q .; then
    docker exec amini-backend amini-server audit-event -type backup.created -object-type backup -object-id "$(basename "$1")" -result success -metadata-json '{"source":"scripts/backup.sh"}' >/dev/null 2>&1 || echo "warning: backup audit hook failed" >&2
  fi
}

mkdir -p "$BACKUP_DIR"
timestamp="$(date -u +%Y%m%dT%H%M%SZ)"
base="$BACKUP_DIR/amini-${timestamp}.dump"
plain="${base}.tmp"
encrypted="${base}.enc"
checksum="${encrypted}.sha256"
trap 'rm -f "$plain"' EXIT

# pg_dump runs inside the PostgreSQL container so the dump tool version matches the server.
docker exec "$POSTGRES_CONTAINER" pg_dump \
  -U "$POSTGRES_USER" \
  -d "$POSTGRES_DB" \
  --format=custom \
  --no-owner \
  --no-privileges >"$plain"

openssl enc -aes-256-cbc -pbkdf2 -iter 600000 -salt \
  -in "$plain" \
  -out "$encrypted" \
  -pass env:BACKUP_PASSPHRASE
rm -f "$plain"

sha256sum "$encrypted" >"$checksum"
chmod 600 "$encrypted" "$checksum"

# Retention is measured in whole days. Only files created by this script are removed.
find "$BACKUP_DIR" -maxdepth 1 -type f \( -name 'amini-*.dump.enc' -o -name 'amini-*.dump.enc.sha256' \) -mtime +"$RETENTION_DAYS" -delete

record_audit_hook "$encrypted"
printf 'backup_created=%s\nchecksum=%s\n' "$encrypted" "$checksum"
