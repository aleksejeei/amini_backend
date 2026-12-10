#!/usr/bin/env bash
set -euo pipefail

BASE_URL="${BASE_URL:-http://localhost:8000}"
PASSWORD="${SMOKE_PASSWORD:-N0thEncountered!}"
WORKDIR="$(mktemp -d)"
trap 'rm -rf "$WORKDIR"' EXIT

need() { command -v "$1" >/dev/null 2>&1 || { echo "$1 is required" >&2; exit 2; }; }
need curl; need openssl; need python3

json_field() { python3 -c 'import json,sys; print(json.load(sys.stdin)[sys.argv[1]])' "$1"; }
json_nested() { python3 -c 'import json,sys; print(json.load(sys.stdin)[sys.argv[1]][sys.argv[2]])' "$1" "$2"; }
device_key() {
  openssl genrsa -out "$WORKDIR/device.pem" 2048 >/dev/null 2>&1
  openssl rsa -in "$WORKDIR/device.pem" -pubout -outform DER 2>/dev/null | base64 -w0
}
register_user() {
  curl -fsS -X POST "$BASE_URL/register" -H 'Content-Type: application/json' \
    -d "{\"username\":\"$1\",\"password\":\"$PASSWORD\",\"consent\":{\"accepted\":true,\"policy_version\":\"smoke-1\"}}" >/dev/null
}
login_user() {
  curl -fsS -c "$WORKDIR/$1.cookies" -X POST "$BASE_URL/login" -H 'Content-Type: application/json' \
    -d "{\"username\":\"$1\",\"password\":\"$PASSWORD\",\"device\":{\"name\":\"smoke-cli\"}}"
}

suffix="$(date +%s%N | tail -c 8)"
user_a="smokea${suffix}"; user_b="smokeb${suffix}"
curl -fsS "$BASE_URL/healthz" >/dev/null
curl -fsS "$BASE_URL/readyz" >/dev/null
register_user "$user_a"; register_user "$user_b"
login_a="$(login_user "$user_a")"; login_b="$(login_user "$user_b")"
token_a="$(printf '%s' "$login_a" | json_field access_token)"
token_b="$(printf '%s' "$login_b" | json_field access_token)"
device_a="$(printf '%s' "$login_a" | json_field device_id)"
device_b="$(printf '%s' "$login_b" | json_field device_id)"
user_b_id="$(printf '%s' "$login_b" | json_nested user id)"

key_a="$(device_key)"; key_b="$(device_key)"
curl -fsS -X POST "$BASE_URL/devices" -H "Authorization: Bearer $token_a" -H 'Content-Type: application/json' -d "{\"pubkey\":\"$key_a\"}" >/dev/null
curl -fsS -X POST "$BASE_URL/devices" -H "Authorization: Bearer $token_b" -H 'Content-Type: application/json' -d "{\"pubkey\":\"$key_b\"}" >/dev/null
curl -fsS "$BASE_URL/users/$user_b_id/keys" -H "Authorization: Bearer $token_a" |
  python3 -c 'import json,sys; data=json.load(sys.stdin); assert data["user_id"] and data["devices"] and data["devices"][0]["pubkey"]'

refresh_response="$(curl -fsS -b "$WORKDIR/${user_a}.cookies" -c "$WORKDIR/${user_a}.cookies" -X POST "$BASE_URL/auth/refresh")"
token_a="$(printf '%s' "$refresh_response" | json_field access_token)"

group_response="$(curl -fsS -X POST "$BASE_URL/groups" -H "Authorization: Bearer $token_a" -H 'Content-Type: application/json' \
  -d "{\"name\":\"smoke-$suffix\",\"member_ids\":[\"$user_b_id\"]}")"
chat_id="$(printf '%s' "$group_response" | json_field chat_id)"
curl -fsS "$BASE_URL/groups/$chat_id" -H "Authorization: Bearer $token_b" |
  python3 -c 'import json,sys; data=json.load(sys.stdin); assert data["type"] == "group" and len(data["members"]) == 2'

blob="$WORKDIR/blob.bin"; openssl rand 128 > "$blob"
upload_response="$(curl -fsS -X POST "$BASE_URL/files" -H "Authorization: Bearer $token_a" \
  -F "chat_id=$chat_id" -F declared_type=text/plain -F "file=@$blob;type=application/octet-stream")"
file_id="$(printf '%s' "$upload_response" | json_field file_id)"
curl -fsS "$BASE_URL/files/$file_id" -H "Authorization: Bearer $token_b" -o "$WORKDIR/download.bin"
cmp "$blob" "$WORKDIR/download.bin"

backup="$(openssl rand -base64 96 | tr -d '\n')"
curl -fsS -X PUT "$BASE_URL/devices/$device_a/key-backup" -H "Authorization: Bearer $token_a" \
  -H 'Content-Type: application/json' -d "{\"encrypted_blob\":\"$backup\"}" >/dev/null
curl -fsS "$BASE_URL/me/key-backups" -H "Authorization: Bearer $token_a" |
  python3 -c 'import json,sys; data=json.load(sys.stdin); assert any(item["device_id"] == sys.argv[1] for item in data["items"])' "$device_a"

openssl ecparam -name prime256v1 -genkey -noout -out "$WORKDIR/push.pem"
push_p256dh="$(openssl ec -in "$WORKDIR/push.pem" -pubout -outform DER 2>/dev/null | tail -c 65 | base64 -w0 | tr '+/' '-_' | tr -d '=')"
push_auth="$(openssl rand 16 | base64 -w0 | tr '+/' '-_' | tr -d '=')"
curl -fsS -X POST "$BASE_URL/push/subscribe" -H "Authorization: Bearer $token_a" -H 'Content-Type: application/json' \
  -d "{\"endpoint\":\"https://push.example.invalid/smoke-endpoint-$suffix\",\"keys\":{\"p256dh\":\"$push_p256dh\",\"auth\":\"$push_auth\"}}" >/dev/null

curl -fsS "$BASE_URL/chats" -H "Authorization: Bearer $token_a" |
  python3 -c 'import json,sys; data=json.load(sys.stdin); assert any(item["id"] == sys.argv[1] for item in data["items"])' "$chat_id"
curl -fsS "$BASE_URL/sync?since_seq=0&limit=100" -H "Authorization: Bearer $token_b" |
  python3 -c 'import json,sys; data=json.load(sys.stdin); assert "events" in data and "last_seq" in data and "has_more" in data'

curl -fsS -X POST "$BASE_URL/logout" -H "Authorization: Bearer $token_a" >/dev/null
curl -fsS -X POST "$BASE_URL/logout" -H "Authorization: Bearer $token_b" >/dev/null

echo "smoke_ok base_url=$BASE_URL chat_id=$chat_id file_id=$file_id device_a=$device_a device_b=$device_b"
