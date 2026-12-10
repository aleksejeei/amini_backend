# HTTPS/WSS через внешний reverse proxy

Backend принимает plain HTTP на порту `8000` и не содержит встроенного TLS-контейнера. В Docker Compose приложение публикуется как `127.0.0.1:8000 -> 8000`; публичные HTTPS/WSS должны терминироваться reverse proxy на VPS (nginx, Caddy, HAProxy или ingress уже существующей инфраструктуры).

## Требования к proxy

- проксировать `/` на `http://127.0.0.1:8000`;
- включить HTTP Upgrade для `GET /ws` / WebSocket;
- не требовать от backend авторизации по query string: JWT в URL запрещён контрактом;
- передавать `X-Forwarded-For` или `X-Real-IP` только от доверенного proxy;
- не логировать refresh cookies, Authorization headers и push endpoint query/URLs.

Примерная server-side схема:

```text
client HTTPS/WSS → reverse proxy :443 → backend 127.0.0.1:8000
```

## Production env

```bash
APP_ENV=production
COOKIE_SECURE=true
TRUST_PROXY_HEADERS=true
ALLOWED_ORIGINS=https://chat.example.com
JWT_SECRET=<at least 32 random bytes>
```

`TRUST_PROXY_HEADERS=true` включайте только когда backend доступен исключительно через доверенный reverse proxy. Если backend напрямую доступен из недоверенной сети, клиент сможет подделать client IP и обойти/сместить rate limiting.

## WebSocket

Клиенты должны использовать `wss://<domain>/ws`. После upgrade первым сообщением отправляется `auth` event с access token внутри WebSocket payload.

## Метрики

`/metrics` не должен быть публичным. Backend дополнительно разрешает endpoint только для `METRICS_ALLOWED_CIDRS`; рекомендуемый вариант — scraping из внутренней сети/VPN или полное закрытие route на reverse proxy.
