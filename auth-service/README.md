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

### Staff authorization API used by User Service

- `GET /internal/v1/auth/staff/accounts/{staffID}/authorization`
- `POST /internal/v1/auth/staff/authorization/roles/grant`
- `POST /internal/v1/auth/staff/authorization/roles/revoke`

The versioned API requires `X-Contract-Version: 1`. Snapshot reads carry request and
correlation IDs. Grant/revoke requests include `api_version`, actor and target staff IDs,
expected authorization revision, role code, a 64-character hexadecimal idempotency key,
request ID and correlation ID. The idempotency key is deterministically mapped to the
UUID command key in `auth.authorization_commands`; reusing a key for another command
returns 409. Request/correlation metadata is stored in `auth.security_events` and copied
to the transactional audit outbox. Successful reads and commands return the same snapshot:
`staff_id`, `auth_status`, `role_codes`, `permissions`,
`authorization_revision`, `login_email` and `api_version`.

Auth verifies that the asserted actor is an active administrator. User Service must fail
closed if Auth is unavailable, returns a non-success status, or returns an invalid snapshot.
The earlier PUT/DELETE role routes remain only for staged compatibility.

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

### Initial administrator bootstrap

- `INITIAL_ADMIN_EMAIL` — email for the first administrator.
- `INITIAL_ADMIN_PASSWORD` — initial password (minimum 8 characters).

At startup, Auth checks the Auth-owned role assignments under the same advisory
transaction lock used for staff authorization mutations. If no administrator role
assignment exists, it creates the active Auth account, assigns the
`administrator` role, and records a system security event in one transaction.
If an administrator already exists, startup does not modify any account, regardless
of the current environment values. If no administrator exists and the credentials
are absent or invalid, startup fails closed.

The User-owned staff profile and authorization projection are synchronized by the
existing staff-session flow after the administrator completes the first-login MFA
enrollment; Auth does not write User-owned tables.

## PostgreSQL persistence

Staff credentials, staff sessions, MFA challenges, TOTP device rotations, recovery-code
digests, password changes, session revocation, and staff audit events are persisted through
the production PostgreSQL repository adapter in `internal/repo`. The HTTP layer is wired
to a concrete `StaffAuthService` at process startup; it does not receive a nil AuthAPI.

Configure `AUTH_DATABASE_URL` for the `tele_arch` database with the least-privilege
`auth_runtime` database role. Readiness requires `current_user = session_user = auth_runtime`,
`NOSUPERUSER`, `NOBYPASSRLS`, the fixed Auth search path and only the documented Auth-owned
table/sequence grants. Auth Service does not use a superuser, migration identity, User/Lessons
schema access or custom GUCs to bypass row security.

Readiness checks PostgreSQL connectivity, all required staff-auth tables, and the table
privileges needed for staff authentication and auditing. A missing database URL, stopped
database, missing schema, or insufficient grants keeps `/health/ready` unavailable.
The service does not create the database or apply migrations; schema ownership and
migration execution remain deployment responsibilities.

The internal staff-session validation endpoint continues to accept legacy requests that
forward only the session token. When an internal caller forwards either the
`X-CSRF-Token` header or the `staff_csrf` cookie, both values are required and must match
the CSRF-token digest belonging to the exact validated session. External routes and
browser cookie contracts are unchanged.
