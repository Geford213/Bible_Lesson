# Auth Service

Auth Service owns staff credentials, MFA, and authenticated staff sessions.

## Migrated production code

The application core was extracted from `Quantum103/Telegramm-Bot` at source commit
`320948d0c9c3abd5eca55facce1a64d85a2ce3e6`.

| Target package | Original source |
| --- | --- |
| `internal/auth` | `backend/internal/auth` |
| `internal/domain` | `backend/internal/domain` authentication types and shared domain errors |
| `internal/service` | `backend/internal/service` staff authentication and MFA services |
| `internal/httpapi` | `backend/internal/httpserver` authentication transport, session security, and rate limiting |

The existing business logic was retained for PBKDF2-HMAC-SHA256 password hashes, one-time
MFA challenges, TOTP verification, encrypted MFA seeds, recovery-code hashing, opaque
session tokens, idle timeouts, session rotation/revocation, and password-change invalidation.

## External API contract

The service registers the existing staff-auth endpoints without changing their paths,
HTTP methods, cookie names, or response field names:

- `POST /api/v1/staff/auth/login`
- `POST /api/v1/staff/auth/mfa/verify`
- `GET /api/v1/staff/auth/me`
- `POST /api/v1/staff/auth/logout`
- `POST /api/v1/staff/auth/password`
- `GET /api/v1/staff/auth/mfa/status`
- `POST /api/v1/staff/auth/mfa/device/rotation/start`
- `POST /api/v1/staff/auth/mfa/device/rotation/complete`
- `POST /api/v1/staff/auth/mfa/device/rotation/cancel`
- `POST /api/v1/staff/auth/mfa/recovery-codes/rotate`
- `GET /api/v1/staff/auth/sessions`
- `DELETE /api/v1/staff/auth/sessions/{sessionID}`
- `POST /api/v1/staff/auth/sessions/revoke-others`
- `POST /api/v1/miniapp/auth/session`
- `GET /api/v1/miniapp/auth/session`
- `POST /api/v1/miniapp/auth/logout`

Telegram Mini App authorization validates the signed `X-Telegram-Init-Data` header,
checks its age on exchange, prevents replay of the signed hash, and creates opaque
server-side sessions in Redis. Only the session-token digest and verified Telegram
identity are stored. Mini App cookies retain the `miniapp_session` name and
`/api/v1/miniapp/` path.

Session and CSRF cookies keep the source names and paths. Unsafe browser requests require
same-origin validation and the double-submit CSRF token. Rate-limiting logic was moved with
the service, including Redis-backed login and sensitive-action limiters.

## Internal service contract

Other backend services can validate staff sessions through:

`POST /internal/v1/auth/session/validate`

Request JSON: `{"session_token":"..." }`. The response contains a non-secret staff
identity projection.

Other services can validate Mini App sessions through:

`POST /internal/v1/auth/miniapp/session/validate`

Request JSON contains `session_token` and the signed `init_data`. The service checks
that both resolve to the same Telegram account and returns the verified Telegram user
projection and session expiry.

After personal-data deletion, User Service can invalidate every Mini App session for an
account through:

`POST /internal/v1/auth/miniapp/sessions/revoke-user`

Request JSON: `{"telegram_id":123456789}`. This internal action revokes the account's
active session keys and associated Redis index.

All internal endpoints are protected by `X-Internal-Service-Token`. They return only
non-secret identity projections and never expose session tokens or CSRF hashes. The gateway
must overwrite the internal token header and must not expose the `/internal/` namespace
to external clients.

## Configuration

- `AUTH_SERVICE_HTTP_ADDR` (default `:8081`)
- `AUTH_COOKIE_SECURE` (default `true`)
- `INTERNAL_SERVICE_TOKEN` (required for internal validation)
- `AUTH_MFA_ENCRYPTION_KEY` (base64-encoded 32-byte key)
- `TELEGRAM_BOT_TOKEN` (required for Telegram Mini App authentication)
- `REDIS_ADDR` (default `redis:6379`)
- `REDIS_PASSWORD`
- `REDIS_DB` (default `0`)
- `TRUSTED_UPSTREAM_PROXY_CIDR` (comma-separated trusted proxy CIDRs; only those peers may supply `X-Real-IP`)

## Persistence boundary and readiness

The HTTP transport and application core use an explicit `AuthAPI` port. No handler opens a
database connection or imports a SQL driver. The PostgreSQL implementation of the staff
credential/session/MFA store and durable staff audit-event storage are deliberately deferred to the separately requested database
stage, together with all SQL schema and migration files.

Until that adapter is connected, the service fails closed: authenticated endpoints return
`503 temporarily_unavailable` and `/health/ready` remains `503 not_ready`. The process may
still answer `/health/live`. This is intentional and prevents the extracted service from
pretending that authentication is operational without persistent session storage.
