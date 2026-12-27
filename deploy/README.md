# Tele_arch deployment

This directory contains deployment-only helpers. The stack definition is at the repository root in `docker-compose.yml`; the Nginx template is in `nginx/default.conf.template`.

## Processes and ports

| Component | Docker DNS name | Container listen address |
|---|---|---:|
| Gateway | `gateway` | `:8080` |
| Auth Service | `auth-service` | `:8081` |
| User Service | `user-service` | `:8082` |
| Lessons | `lessons` | `:8083` |
| importDOCX | `importdocx` | `:8084` |
| Lessons Bot | `lessons-bot` | `:8085` |
| Notifications Bot | `notifications-bot` | `:8086` |
| Redis | `redis` | `:6379` |

Nginx is the only service with a host port binding, and it is bound to loopback by default (`127.0.0.1:8080`). Point the host's public TLS reverse proxy at `http://127.0.0.1:8080`. Nginx serves the frontend and forwards only the public API and health paths to the Gateway. The Gateway is the only application ingress; no internal service, bot, or Redis port is published to the host. The Gateway does not proxy `/internal/` paths.

The edge proxy must set `Host`, `X-Forwarded-For`, and `X-Forwarded-Proto`. Nginx trusts those values only from `TRUSTED_UPSTREAM_PROXY_CIDR`, then overwrites client-supplied `X-Real-IP` and `X-Forwarded-For` before proxying. Cookies and `Set-Cookie` are passed through without rewriting their attributes. WebSocket upgrade headers are preserved, SSE buffering is disabled, and DOCX requests are capped at 8 MiB + 64 KiB.

## Configure and start

1. Copy `.env.example` to `.env` and protect it (`chmod 600 .env`).
2. Generate each peer credential separately with `openssl rand -hex 32`; never reuse a token: `AUTH_TOKEN_USER_SERVICE`, `AUTH_TOKEN_LESSONS`, `AUTH_TOKEN_IMPORTDOCX`, `USER_TOKEN_LESSONS`, `USER_TOKEN_LESSONS_BOT`, `USER_TOKEN_NOTIFICATIONS_BOT`, `LESSONS_TOKEN_USER_SERVICE`, `LESSONS_TOKEN_LESSONS_BOT`, and `LESSONS_TOKEN_IMPORTDOCX`. The Gateway receives none. Also set a persistent Base64-encoded 32-byte `AUTH_MFA_ENCRYPTION_KEY`, a Base64-encoded 32-byte `STAFF_REFERRAL_HMAC_KEY`, Telegram bot tokens, and `REDIS_PASSWORD` for production.
3. Set `TELEGRAM_WEBAPP_URL` to the public HTTPS Mini App URL and replace the example `LESSONS_PUBLIC_ORIGIN` with the exact public HTTPS origin (scheme + host, no path).
4. Configure `TRUSTED_UPSTREAM_PROXY_CIDR` to the immediate source address of the host TLS proxy. Compose automatically configures Gateway to trust only the Nginx container IP (`DOCKER_NGINX_IPV4/32`). Keep Docker subnets and static addresses non-overlapping with host/VPN routes.
5. Validate and start:

   ```sh
   docker compose config --quiet
   docker compose build
   docker compose up -d
   docker compose ps
   ```

The service modules use Go 1.27.x. Individual images are built from the repository root so each module can resolve the local `../shared` module replacement. Images run as non-root with read-only root filesystems and dropped Linux capabilities.

## Database boundary and readiness

This stack deliberately does not define a PostgreSQL container, PostgreSQL volume, SQL schema, role bootstrap, migration runner, or migration command. PostgreSQL must be provided separately and configured with the service-specific variables: `AUTH_DATABASE_URL` must authenticate as `auth_runtime`; User Service uses distinct `user_runtime` and `user_system` credentials (`DATABASE_USER`, `DATABASE_SYSTEM_USER`, `DATABASE_PASSWORD`, `DATABASE_SYSTEM_PASSWORD`); Lessons uses `lessons_runtime` and `lessons_system` in its two DSNs. Runtime roles must be `NOSUPERUSER NOBYPASSRLS`; system roles must be `NOSUPERUSER BYPASSRLS`. Configure database grants so each service can access only its owned tables and explicitly required shared contracts. Provision databases, roles, grants, schema and migrations before starting DB-backed services. An empty or unavailable database is not replaced with an in-memory or fake store.

The applications expose `/health/live` separately from `/health/ready`. Container liveness checks use only `/health/live`; a process can therefore stay running while a database-dependent readiness check correctly reports HTTP 503 with status `not_ready`. Do not change those checks to report ready merely because the HTTP process is alive.

The service-to-service network is Docker-internal and provides DNS-based communication between modules. Components that must reach an external PostgreSQL endpoint or Telegram's Bot API are additionally attached to a separate egress network; Gateway and Nginx do not receive that egress attachment. Redis is provided internally only for Auth Service rate limiting and Mini App sessions. It is not published to a host port and is attached to a dedicated internal Docker network.

## Trusted Gateway forwarding boundary

Nginx accepts forwarded scheme information only from `TRUSTED_UPSTREAM_PROXY_CIDR`, then overwrites forwarding headers before proxying. Compose passes `TRUSTED_PROXY_CIDRS=${DOCKER_NGINX_IPV4}/32` to Gateway, matching the Nginx container's static edge-network address. Gateway accepts `X-Forwarded-Proto` and `X-Forwarded-For` only from that peer; requests from other peers do not inherit client-supplied forwarding headers. Keep `DOCKER_NGINX_IPV4` and the Compose trust CIDR synchronized when changing network addresses. The HTTPS Origin/CSRF flow must still be exercised through the real host TLS proxy before production.

CI validates Compose, Dockerfiles and Nginx syntax without starting application containers, provisioning PostgreSQL, or requiring production secrets. The frontend build job skips itself until the frontend migration supplies `web/package.json` and `web/package-lock.json`.


## HTTP streaming and shutdown

TASK 6 updates the shared HTTP runner to use a 5-second header deadline and a 60-second request-read deadline while intentionally leaving the global `WriteTimeout` unset for streaming and protocol upgrades. Gateway upstream transport bounds dial/TLS/header waits and connection pools without a total client timeout that would cut off long-lived responses. User Service registers upgraded WebSocket connections and closes them before HTTP shutdown. These are code-level changes; validate SSE/WebSocket traffic through the actual host TLS proxy and Nginx before production.
