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
2. Set a random `INTERNAL_SERVICE_TOKEN`, a persistent Base64-encoded 32-byte `AUTH_MFA_ENCRYPTION_KEY`, and the Telegram bot tokens. Set `REDIS_PASSWORD` for production.
3. Set `TELEGRAM_WEBAPP_URL` to the public HTTPS Mini App URL.
4. Configure `TRUSTED_UPSTREAM_PROXY_CIDR` to the immediate source address of the host TLS proxy. Keep the Docker subnet, gateway and static Nginx IP non-overlapping with host/VPN routes.
5. Validate and start:

   ```sh
   docker compose config --quiet
   docker compose build
   docker compose up -d
   docker compose ps
   ```

The service modules use Go 1.27.x. Individual images are built from the repository root so each module can resolve the local `../shared` module replacement. Images run as non-root with read-only root filesystems and dropped Linux capabilities.

## Database boundary and readiness

This stack deliberately does not define a PostgreSQL container, PostgreSQL volume, SQL schema, role bootstrap, migration runner, or migration command. PostgreSQL must be provided separately and configured through `DATABASE_URL` after the database migration/integration work is complete. An empty or unavailable database is not replaced with an in-memory or fake store.

The applications expose `/health/live` separately from `/health/ready`. Container liveness checks use only `/health/live`; a process can therefore stay running while a database-dependent readiness check correctly reports HTTP 503 with status `not_ready`. Do not change those checks to report ready merely because the HTTP process is alive.

The service-to-service network is Docker-internal and provides DNS-based communication between modules. Components that must reach an external PostgreSQL endpoint or Telegram's Bot API are additionally attached to a separate egress network; Gateway and Nginx do not receive that egress attachment. Redis is provided internally only for Auth Service rate limiting and Mini App sessions. It is not published to a host port and is attached to a dedicated internal Docker network.

## Important Gateway forwarding dependency

The current Gateway proxy director derives `X-Forwarded-Proto` from the Gateway's own inbound TLS state. Since Nginx connects to Gateway over the private Docker HTTP network, that implementation can overwrite Nginx's correctly validated public `X-Forwarded-Proto: https` value with `http` before forwarding to Auth Service. This deployment-only change cannot fix that behavior without editing Gateway production code, which is outside this task's allowed scope. Before production, the Gateway migration must be updated to accept forwarded scheme only from its explicitly trusted Nginx peer (or an equivalent authenticated edge contract), and the Origin/CSRF flow must be tested through the real TLS proxy.

CI validates Compose, Dockerfiles and Nginx syntax without starting application containers, provisioning PostgreSQL, or requiring production secrets. The frontend build job skips itself until the frontend migration supplies `web/package.json` and `web/package-lock.json`.


## HTTP streaming limitation in the current shared transport

Nginx allows long-lived SSE responses with buffering disabled and a 3600-second upstream
read timeout. However, the current `shared/pkg/servicehttp.Run` implementation sets a fixed
30-second Go HTTP `WriteTimeout`. That application-server deadline can terminate an SSE
response before Nginx's timeout is reached. The transport fix belongs in the shared/service
runtime and is outside this infrastructure-only task; verify and update it before relying on
long-lived SSE in production.
