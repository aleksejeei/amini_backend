#!/usr/bin/env bash
set -euo pipefail

BASE_URL="${BASE_URL:-http://localhost:8080}"
PASSWORD="${SMOKE_PASSWORD:-N0thEncountered!}"
WORKDIR="$(mktemp -d)"
trap 'rm -rf "$WORKDIR"' EXIT

need() {
  command -v "$1" >/dev/null 2>&1 || { echo "$1 is required" >&2; exit 2; }
}
need curl
need openssl
need python3

json_field() {
  python3 -c 'import json,sys; print(json.load(sys.stdin)[sys.argv[1]])' "$1"
}
json_nested() {
  python3 -c 'import json,sys; print(json.load(sys.stdin)[sys.argv[1]][sys.argv[2]])' "$1" "$2"
}
b64rand() {
  openssl rand -base64 "$1" | tr -d '\n'
}
device_key() {
  openssl genrsa -out "$WORKDIR/device.pem" 2048 >/dev/null 2>&1
  openssl rsa -in "$WORKDIR/device.pem" -pubout -outform DER 2>/dev/null | base64 -w0
}
register_user() {
  local username="$1"
  curl -fsS -X POST "$BASE_URL/register" \
    -H 'Content-Type: application/json' \
    -d "{\"username\":\"$username\",\"password\":\"$PASSWORD\",\"consent\":{\"accepted\":true,\"policy_version\":\"smoke-1\"}}" >/dev/null
}
login_user() {
  local username="$1" key="$2" body
  body=$(cat <<JSON
{"username":"$username","password":"$PASSWORD","device":{"name":"smoke-cli","public_key":"$key","key_algorithm":"RSA-OAEP-SHA-256"}}
JSON
)
  curl -fsS -c "$WORKDIR/${username}.cookies" -X POST "$BASE_URL/login" \
    -H 'Content-Type: application/json' \
    -d "$body"
}

suffix="$(date +%s%N | tail -c 8)"
user_a="smokea${suffix}"
user_b="smokeb${suffix}"

curl -fsS "$BASE_URL/healthz" >/dev/null
curl -fsS "$BASE_URL/readyz" >/dev/null

register_user "$user_a"
register_user "$user_b"
login_a="$(login_user "$user_a" "$(device_key)")"
login_b="$(login_user "$user_b" "$(device_key)")"
token_a="$(printf '%s' "$login_a" | json_field access_token)"
token_b="$(printf '%s' "$login_b" | json_field access_token)"
device_a="$(printf '%s' "$login_a" | json_nested device id)"
device_b="$(printf '%s' "$login_b" | json_nested device id)"

refresh_response="$(curl -fsS -b "$WORKDIR/${user_a}.cookies" -c "$WORKDIR/${user_a}.cookies" -X POST "$BASE_URL/auth/refresh")"
token_a="$(printf '%s' "$refresh_response" | json_field access_token)"

chat_response="$(curl -fsS -X POST "$BASE_URL/chats" \
  -H "Authorization: Bearer $token_a" \
  -H 'Content-Type: application/json' \
  -d "{\"type\":\"direct\",\"user_id\":\"$(printf '%s' "$login_b" | json_nested user id)\"}")"
chat_id="$(printf '%s' "$chat_response" | json_nested chat id)"

ciphertext="$(b64rand 32)"
iv="$(b64rand 12)"
wrapped="$(b64rand 256)"
client_msg_id="$(python3 -c 'import uuid; print(uuid.uuid4())')"
message_body=$(cat <<JSON
{"chat_id":"$chat_id","client_msg_id":"$client_msg_id","type":"text","ciphertext":"$ciphertext","iv":"$iv","keys":[{"device_id":"$device_a","wrapped_key":"$wrapped","algorithm":"RSA-OAEP-SHA-256"},{"device_id":"$device_b","wrapped_key":"$wrapped","algorithm":"RSA-OAEP-SHA-256"}],"mentions":[]}
JSON
)
message_response="$(curl -fsS -X POST "$BASE_URL/chats/$chat_id/messages" \
  -H "Authorization: Bearer $token_a" \
  -H 'Content-Type: application/json' \
  -d "$message_body")"
message_id="$(printf '%s' "$message_response" | json_field message_id)"

curl -fsS "$BASE_URL/history?chat_id=$chat_id&limit=10" \
  -H "Authorization: Bearer $token_b" | python3 -c 'import json,sys; data=json.load(sys.stdin); assert any(item["id"] == sys.argv[1] and item["available"] for item in data["items"])' "$message_id"

curl -fsS "$BASE_URL/sync?since_seq=0&limit=100" \
  -H "Authorization: Bearer $token_b" | python3 -c 'import json,sys; data=json.load(sys.stdin); assert any(item["event_type"] in ("message","unread_update","notification") for item in data["items"])'

curl -fsS -X POST "$BASE_URL/logout" -H "Authorization: Bearer $token_a" >/dev/null
curl -fsS -X POST "$BASE_URL/logout" -H "Authorization: Bearer $token_b" >/dev/null

echo "smoke_ok base_url=$BASE_URL chat_id=$chat_id message_id=$message_id"
