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
2. `db-secret-init` generates nine independent 256-bit service-to-service credentials and persists them in service-scoped named volumes; do not put those peer tokens in `.env`. It also generates and persists the 32-byte Auth MFA encryption key, Platform signed-context keys and `STAFF_REFERRAL_HMAC_KEY`. An optional Base64-encoded 32-byte `STAFF_REFERRAL_HMAC_KEY` may be supplied for an existing deployment, but it must match the persisted key on subsequent starts. Set the Telegram bot tokens required by the bot containers and a strong `REDIS_PASSWORD` for production.
3. Set `TELEGRAM_WEBAPP_URL` to the public HTTPS Mini App URL and replace the example `LESSONS_PUBLIC_ORIGIN` with the exact public HTTPS origin (scheme + host, no path).
4. Configure `TRUSTED_UPSTREAM_PROXY_CIDR` to the immediate source address of the host TLS proxy. Compose automatically configures Gateway to trust only the Nginx container IP (`DOCKER_NGINX_IPV4/32`). Keep Docker subnets and static addresses non-overlapping with host/VPN routes.
5. Validate and start:

   ```sh
   docker compose config --quiet
   docker compose build
   docker compose up -d
   docker compose ps
   ```

The service modules use Go 1.27.x. Individual images are built from the repository root so each module can resolve the local `../shared` module replacement. The migration runner and Platform key provisioner are also built from the repository root. Images run as non-root with read-only root filesystems and dropped Linux capabilities.

## PostgreSQL, Redis and readiness

PostgreSQL and Redis are part of this Compose stack. PostgreSQL is private to `database_net`, Redis is private to `redis_net`, and neither publishes a host port. Auth, User and Lessons receive only their own generated database credentials. Redis is used by Auth and importDOCX and persists its AOF in the `redis_data` named volume. Before Redis starts, the isolated `redis-data-init` one-shot job repairs volume ownership to the image's `redis` account; the Redis server itself runs as that non-root account. This also handles older named volumes left with root-owned files.

On first startup, `db-secret-init` creates independent credentials and signed-context keys in persistent named volumes. PostgreSQL initializes its bootstrap superuser and performs an initial role bootstrap. The `postgres-role-hardening` one-shot job then re-applies the idempotent role bootstrap from persisted secret files when the Compose project is initialized/recreated, synchronizing database role passwords if application credential volumes were intentionally regenerated while the database volume was retained. It also reapplies restricted grants. Keep the PostgreSQL and credential volumes together; do not delete a credential volume independently.

The `db-migrate` one-shot job applies all pending files in `db/migrations/` after role bootstrap. The `platform-key-provisioner` job then installs the persisted Platform and Auth signing keys. Auth, User and Lessons wait for these jobs to complete successfully before starting. The nine internal peer tokens are generated independently and copied only into the two services that share each trust relationship; each application reads them from a read-only secret file. The legacy `lessons_system` BYPASSRLS database login is retired; Lessons uses its signed context with the non-BYPASSRLS `lessons_runtime` role. Migration failure or key provisioning failure therefore blocks dependent services rather than leaving a partially initialized stack running.

Start and inspect the stack:

```sh
docker compose config --quiet
docker compose build
docker compose up -d
docker compose ps
docker compose logs postgres postgres-role-hardening db-migrate platform-key-provisioner redis
```

For infrastructure-only diagnostics, start just PostgreSQL and Redis:

```sh
docker compose up -d postgres redis
docker compose ps postgres redis
docker compose logs db-secret-init postgres redis
```

A normal `docker compose down` preserves data and secret volumes. `docker compose down -v` removes the database and all generated credentials and is a destructive full reset. Use it only when intentionally starting from an empty database.

The applications expose `/health/live` separately from `/health/ready`. Container health checks use readiness, so Compose waits until required dependencies are reachable. A process can be running but remain unhealthy while a database, Redis, a required Telegram integration, or a downstream service is unavailable. Do not weaken readiness checks to report ready merely because the HTTP process is alive.

The service-to-service network is Docker-internal. Components that call Telegram's Bot API are additionally attached to a separate egress network; Gateway and Nginx do not receive that egress attachment. Redis is reachable only by the services attached to its dedicated internal Docker network.

## Trusted Gateway forwarding boundary

Nginx accepts forwarded scheme information only from `TRUSTED_UPSTREAM_PROXY_CIDR`, then overwrites forwarding headers before proxying. Compose passes `TRUSTED_PROXY_CIDRS=${DOCKER_NGINX_IPV4}/32` to Gateway, matching the Nginx container's static edge-network address. Gateway accepts `X-Forwarded-Proto` and `X-Forwarded-For` only from that peer; requests from other peers do not inherit client-supplied forwarding headers. Keep `DOCKER_NGINX_IPV4` and the Compose trust CIDR synchronized when changing network addresses. The HTTPS Origin/CSRF flow must still be exercised through the real host TLS proxy before production.

CI validates Compose, Dockerfiles and Nginx syntax, starts disposable PostgreSQL and Redis containers, runs role bootstrap and migrations, provisions both signed-context keys, then starts Auth, User, Lessons, importDOCX and Gateway and waits for their Docker readiness healthchecks. The bot containers are intentionally not part of this smoke start because their Telegram tokens are deployment-specific inputs. The frontend build workflow and frontend Docker image build also run when `web/package.json` and `web/package-lock.json` are present.


## HTTP streaming and shutdown

TASK 6 updates the shared HTTP runner to use a 5-second header deadline and a 60-second request-read deadline while intentionally leaving the global `WriteTimeout` unset for streaming and protocol upgrades. Gateway upstream transport bounds dial/TLS/header waits and connection pools without a total client timeout that would cut off long-lived responses. User Service registers upgraded WebSocket connections and closes them before HTTP shutdown. These are code-level changes; validate SSE/WebSocket traffic through the actual host TLS proxy and Nginx before production.
