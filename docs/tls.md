# HTTPS/WSS через Caddy reverse proxy

Backend принимает plain HTTP только внутри Docker network. Публичные HTTPS и WSS должны терминироваться reverse proxy. В репозитории добавлен compose profile `tls` с Caddy.

## Локальная проверка

```bash
docker compose --profile tls up --build -d
```

По умолчанию используется `AMINI_DOMAIN=localhost`; Caddy выпустит локальный сертификат через свою internal CA. Браузер/клиент должен доверять этой CA, либо можно проверить endpoint с `-k` только в локальной тестовой среде.

## Production

1. Настроить DNS A/AAAA record на сервер.
2. Открыть inbound TCP 80 и 443.
3. Установить:

```bash
APP_ENV=production
AMINI_DOMAIN=chat.example.com
COOKIE_SECURE=true
TRUST_PROXY_HEADERS=true
ALLOWED_ORIGINS=https://chat.example.com
JWT_SECRET=<at least 32 random bytes>
```

4. Запустить:

```bash
docker compose --profile tls up --build -d
```

Caddy автоматически получит и обновит certificate через ACME. Минимальная версия TLS и cipher suites управляются Caddy; современные версии Caddy поддерживают TLS 1.2+ и предпочитают TLS 1.3.

## WebSocket

WebSocket endpoint остаётся `GET /ws`, но клиенты должны использовать:

```text
wss://<domain>/ws
```

Caddy корректно проксирует HTTP Upgrade. JWT по-прежнему запрещён в URL; сначала клиент открывает WSS, затем отправляет `auth` event.

## Client IP и rate limiting

Caddy передаёт `X-Forwarded-For` и `X-Real-IP`. В production при использовании этого proxy нужно установить `TRUST_PROXY_HEADERS=true`. Не включайте этот флаг, если backend напрямую доступен из недоверенной сети: клиент сможет подделать IP.

## Метрики

`/metrics` проксируется как обычный HTTP route, но backend дополнительно разрешает его только для `METRICS_ALLOWED_CIDRS`. Для внешнего доступа endpoint вернёт `403 ACCESS_DENIED`. Рекомендуемый вариант — scraping только из внутренней сети/VPN.
