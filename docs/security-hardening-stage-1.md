# Security hardening — stage 1

Status: repository changes prepared for the first hardening stage. This is a source/configuration change log, not a penetration-test certificate.

## Changes in this stage

### Database backup handling

- SQL exports are ignored by Git by default. Only source SQL under `backend/db/bootstrap`, `backend/db/migrations` and `backend/db/testdata` is re-included.
- The PostgreSQL role-split instructions now save dumps to a sibling directory outside the repository and create them with restrictive file permissions.
- Backups still contain sensitive personal data. Store them encrypted, restrict access, and delete temporary copies securely when no longer needed.

### Request rate limiting

The frontend Nginx applies a per-client-IP limit to all `/api/` requests:

- sustained rate: 10 requests/second;
- burst: 40 requests;
- simultaneous API connections: 50 per client IP;
- rejected requests receive HTTP 429.

The Mini App additionally applies a shared Redis limit per **verified Telegram user ID** before the request reaches the student/database services:

- GET/HEAD requests: 120 per minute;
- other writes: 30 per minute;
- sending Mini App conversation messages: 10 per minute.

The Telegram ID is extracted only from HMAC-validated Telegram `initData`; query parameters and client-supplied ID headers are ignored. Redis counters use hashed IDs in their keys and are shared between backend instances. If Redis is unavailable, authenticated Mini App requests fail closed with HTTP 503. The existing Redis-backed staff-login limiter remains in place.

These limits are initial protective defaults, not a guarantee against distributed denial-of-service attacks. Review them against real traffic before increasing user count; keep the per-user message limit stricter than general reads.

### Reverse-proxy trust and network exposure

- Compose now uses a dedicated Docker bridge with a configurable subnet/gateway. The default gateway is `172.30.250.1`.
- Nginx trusts `X-Forwarded-For` only from `TRUSTED_UPSTREAM_PROXY_CIDR`, defaulting to `172.30.250.1/32`. Nginx recursively resolves the client address before applying rate limits and forwarding `X-Real-IP` to the backend.
- Set `TRUSTED_UPSTREAM_PROXY_CIDR` to the actual immediate source address of the proxy that connects to the frontend container. Prefer a single IP (/32 or /128), not a broad private subnet.
- The upstream proxy must append the address it observed for the client to `X-Forwarded-For` (for Nginx, `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`). It must not blindly pass through an untrusted client-supplied header.
- PostgreSQL, backend and frontend published ports remain bound to `127.0.0.1`; Redis has no published host port. The public TLS-terminating reverse proxy must expose the frontend only and must not expose backend port 8080 or PostgreSQL port 5432.
- Backend accepts `X-Real-IP` only from exact immediate proxy host routes configured in `TRUSTED_PROXY_CIDRS`; the default is empty (ignore the header). In this Compose topology, determine the frontend Nginx container IP on `app_net` from the live container and configure that exact `/32` or `/128`. Do not trust the entire Docker subnet or use guessed addresses. Go ignores `X-Forwarded-For`.

If the Docker subnet conflicts with a LAN or VPN route, change `DOCKER_APP_SUBNET` and `DOCKER_APP_GATEWAY` together in `.env`; also set `TRUSTED_UPSTREAM_PROXY_CIDR` to the actual source address seen by the frontend container. Do not use `0.0.0.0/0` as a trusted proxy range.

## Deployment checks still required

The repository cannot confirm the live host firewall, external reverse-proxy configuration, TLS certificates, or actual source address seen by the frontend container. After deployment:

1. Check `docker compose config` and confirm all host-published service ports show `127.0.0.1`.
2. Inspect the running frontend config with `docker compose exec frontend nginx -T` and verify the configured `set_real_ip_from` value.
3. Make a request through the real public proxy and verify Nginx access logs identify the actual client IP, not the proxy/gateway IP. If not, correct `TRUSTED_UPSTREAM_PROXY_CIDR` and the upstream `X-Forwarded-For` handling before relying on IP-based limits.
4. Confirm the external proxy routes to the frontend port only. Do not publish backend, PostgreSQL, or Redis ports publicly.
5. Keep backups outside the repository and protected by file-system permissions and encryption.

The Nginx and Redis limits complement TLS, firewall restrictions, session security and monitoring; they do not replace them.
