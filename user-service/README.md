# User Service

Module: `github.com/Quantum103/Tele_arch/user-service`

User Service owns student identity, staff business profiles, curator assignments, referral metadata, Telegram bindings, conversations/messages, notification preferences/history/events, and User-owned privacy records. Auth owns staff credentials, authentication status, role catalogue and role assignments. User stores only a non-authoritative Auth authorization projection; `staff_accounts`, `staff_roles` and `staff_role_assignments` are read-only `security_invoker` compatibility views, not Auth-owned base tables.

## Ownership and security

- Auth Service owns passwords, credential hashes, MFA challenges, staff sessions, Mini App sessions and account lifecycle. User Service never queries its database.
- Lessons Service owns courses, lessons, answers, reviews and learning progress. User Service never reads or writes Lessons tables.
- Every protected Staff request is revalidated by Auth Service using `X-Internal-Service-Token`; local role/assignment permissions are independently checked for sensitive repository reads and writes.
- Mini App requests are revalidated against Auth with the session cookie and `X-Telegram-Init-Data`; Auth must confirm the Telegram identity matches the session owner.
- Unsafe Staff requests require same-origin `Origin` and double-submit `staff_csrf` cookie / `X-CSRF-Token`. Mini App mutations require same-origin Origin. WebSocket upgrades also validate Origin. Only peers in `TRUSTED_PROXY_CIDRS` may supply `X-Forwarded-Proto`.
- Existing Auth session validation does not provide a session-bound CSRF proof. The double-submit check is not equivalent to the stronger session-bound CSRF validation of the monolith; Auth needs to add a CSRF verification result or session-bound digest.
- `/internal/v1/users/` requires `X-Internal-Service-Token`. Never expose `/internal/` through Gateway.

## Public Staff API

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/staff/admin/staff` | List staff business profiles with Auth-owned lifecycle, roles and MFA state |
| POST | `/api/v1/staff/admin/staff` | Create administrator/curator through the idempotent Auth↔User onboarding saga |
| PATCH | `/api/v1/staff/admin/staff/{staffID}/status` | Activate or deactivate Auth-owned staff account |
| POST | `/api/v1/staff/admin/staff/{staffID}/reset-password` | Reset Auth-owned credentials and revoke sessions |
| POST | `/api/v1/staff/admin/staff/{staffID}/reset-mfa` | Reset MFA after fresh administrator proof |
| GET | `/api/v1/staff/admin/students` | Admin student list with Lessons progress enrichment |
| GET | `/api/v1/staff/admin/audit-events` | Read staff audit metadata with cursor pagination |
| PUT | `/api/v1/staff/admin/students/{studentID}/curator` | Atomically assign or transfer curator |
| DELETE | `/api/v1/staff/admin/students/{studentID}/curator` | End current curator assignment |
| POST | `/api/v1/staff/admin/staff/{staffID}/roles` | Request Auth-owned role grant using optimistic revision and idempotency |
| DELETE | `/api/v1/staff/admin/staff/{staffID}/roles/{roleCode}` | Request Auth-owned role revocation using optimistic revision and idempotency |
| GET | `/api/v1/staff/students` | Students visible to current curator/admin |
| PUT | `/api/v1/staff/students/{studentID}/label` | Set staff-only student label |
| POST | `/api/v1/staff/students/{studentID}/conversation` | Ensure a conversation for an authorized curator |
| GET | `/api/v1/staff/conversations` | Conversations visible to the current curator/admin |
| GET | `/api/v1/staff/conversations/unread` | Unread message count |
| GET | `/api/v1/staff/conversations/events` | Authenticated WebSocket change signal |
| GET | `/api/v1/staff/conversations/{conversationID}/messages` | Read authorized messages |
| POST | `/api/v1/staff/conversations/{conversationID}/messages` | Send staff message |
| POST | `/api/v1/staff/conversations/{conversationID}/read` | Mark conversation messages read |
| GET/POST | `/api/v1/staff/referral-link` | Read or create standard staff referral links |
| GET | `/api/v1/staff/telegram/status` | Telegram binding status |
| POST | `/api/v1/staff/telegram/link-token` | Issue one-time Telegram binding token |
| GET | `/api/v1/staff/telegram/notifications` | Notification history |
| GET/PUT | `/api/v1/staff/telegram/preferences` | Read/update notification preferences |

Staff lifecycle requests enter through User Service but Auth remains the authority for credentials, account status, role assignments, MFA and sessions. Creation is a cross-service onboarding saga: Auth first provisions an inactive credential record with a durable idempotency key; User stores its business profile and role-command reservation; Auth grants the initial role and activates the account with a durable activation marker; User then synchronizes the versioned authorization projection. The temporary password is returned only after the saga completes. Reusing the same key resumes an ambiguous operation; reusing it for different input is rejected. New clients should send exactly one 64-character hexadecimal `Idempotency-Key` header; older clients that omit it remain compatible because User derives a stable key from the authenticated administrator ID and normalized request payload. A malformed or duplicate explicit header is rejected. The frontend persists pending keys in local storage, scoped to the authenticated administrator, so retries survive reloads and tab closure. It keeps the key until the administrator explicitly finishes handing over the temporary password; if the tab closes after the server committed but before the password was retained, the same request can be replayed to retrieve the original credential. Password/MFA reset and status changes remain Auth-owned; User never writes credential, MFA or session tables.

## Public Mini App API

All Mini App paths require the `miniapp_session` cookie and `X-Telegram-Init-Data`.

| Method | Path | Purpose |
|---|---|---|
| POST | `/api/v1/miniapp/registration` | Ensure student profile and initial curator assignment |
| GET | `/api/v1/miniapp/privacy/export` | Export User and Lessons data |
| DELETE | `/api/v1/miniapp/privacy/data` | Delete Lessons data, revoke Auth Mini App sessions, then delete User data |
| GET | `/api/v1/miniapp/privacy` | Compatibility export alias |
| DELETE | `/api/v1/miniapp/privacy` | Compatibility delete alias |
| GET | `/api/v1/miniapp/conversation` | Read conversation, messages and unread count |
| GET | `/api/v1/miniapp/conversation/unread` | Unread count |
| GET | `/api/v1/miniapp/conversation/messages?before_message_id={id}` | Paginated message history |
| POST | `/api/v1/miniapp/conversation/messages` | Send message with `{"idempotency_key":"...","body_text":"..."}` |
| POST | `/api/v1/miniapp/conversation/read` | Mark own conversation read |

Course catalog, course/lesson learning, answers and review handlers are deliberately not registered in User Service; they belong to Lessons.

## Internal Bot HTTP contracts

All routes below require `X-Internal-Service-Token` and must remain private.

### Student and referral contracts

| Method | Path | Body / result |
|---|---|---|
| GET | `/internal/v1/users/students/telegram/{telegramID}` | Student profile by Telegram ID |
| GET | `/internal/v1/users/students/{studentID}` | Student profile by ID |
| POST | `/internal/v1/users/students/ensure` | `{"telegram_id":123,"display_name":"...","telegram_username":"...","preferred_name":"..."}`; ensure student and attempt least-loaded curator assignment |
| POST | `/internal/v1/users/students/referrals/redeem` | `{"student_id":123,"code":"c_..."}`; atomically redeem referral |
| GET | `/internal/v1/users/students/{studentID}/cabinet` | User profile/unread plus Lessons cabinet data |

### Staff Telegram and notifications

| Method | Path | Body / result |
|---|---|---|
| GET | `/internal/v1/users/staff/telegram/{telegramID}` | Staff Telegram binding lookup |
| POST | `/internal/v1/users/staff/telegram/bind` | `{"telegram_id":123,"username":"...","token":"..."}`; consume one-time link token |
| GET | `/internal/v1/users/staff/{staffID}/notifications/preferences` | Read preferences |
| PUT | `/internal/v1/users/staff/{staffID}/notifications/preferences` | Replace preference object |
| GET | `/internal/v1/users/staff/{staffID}/notifications` | Notification history |
| POST | `/internal/v1/users/staff/{staffID}/notifications/restore` | Restore/requeue eligible notifications |
| POST | `/internal/v1/users/staff/event-notifications/claim` | Optional `{"lease_seconds":120}`; claim event for worker |
| POST | `/internal/v1/users/staff/event-notifications/{eventID}/sent` | Mark sent |
| POST | `/internal/v1/users/staff/event-notifications/{eventID}/retry` | `{"code":"...","delay_seconds":60}`; schedule retry |
| POST | `/internal/v1/users/staff/event-notifications/{eventID}/failed` | `{"code":"..."}`; permanent failure |
| POST | `/internal/v1/users/staff/event-notifications/{eventID}/cancelled` | Mark cancelled |

### Conversation contracts

| Method | Path | Body / result |
|---|---|---|
| GET | `/internal/v1/users/students/{studentID}/conversation` | Get or create active conversation |
| GET | `/internal/v1/users/students/{studentID}/conversation/messages` | Message history; supports `before_message_id` and `limit` |
| POST | `/internal/v1/users/students/{studentID}/conversation/messages` | `{"telegram_chat_id":123,"telegram_message_id":456,"body_text":"..."}`; inbound student message |
| POST | `/internal/v1/users/conversations/{conversationID}/staff-messages` | `{"staff_id":123,"body_text":"..."}`; send staff message with local authorization |
| POST | `/internal/v1/users/conversations/{conversationID}/read` | `{"staff_id":123}`; mark read with local authorization |

JSON endpoints return JSON reads/creates and HTTP 204 for state transitions. Domain error mapping uses 400 invalid input, 404 missing resource, 409 conflict/invalid state, 429 rate limiting, 500 unexpected persistence errors and 503 unavailable upstream dependency.

## Required upstream HTTP contracts

### Auth Service contracts

Implemented session operations:
- `POST /internal/v1/auth/session/validate` with `{"session_token":"..."}`
- `POST /internal/v1/auth/miniapp/session/validate` with `{"session_token":"...","init_data":"..."}`
- `POST /internal/v1/auth/miniapp/sessions/revoke-user` with `{"telegram_id":123}`

The following Auth-owned staff-management contracts are registered and consumed by User Service. Every route requires `X-Internal-Service-Token` from the `user-service` caller; no public request is proxied directly to these handlers.

- `GET /internal/v1/auth/staff/management-directory?actor_staff_id={id}` returns credential/account status, roles, password-change and MFA state from Auth.
- `POST /internal/v1/auth/staff/bootstrap/administrator` creates the first administrator only before any administrator-role assignment has existed; it never promotes an existing account.
- `POST /internal/v1/auth/staff/accounts/provision-idempotent` creates an inactive credential record bound to a stable idempotency key and request fingerprint.
- `POST /internal/v1/auth/staff/accounts/{staffID}/provisioning/activate` atomically activates the account and completes the durable onboarding marker.
- `PATCH /internal/v1/auth/staff/accounts/{staffID}/status`, `POST .../{staffID}/password/reset` and `POST .../{staffID}/mfa/reset` perform Auth-owned lifecycle operations.
- `GET /internal/v1/auth/staff/accounts/{staffID}/authorization` returns the versioned snapshot DTO `staff_id`, `auth_status`, `role_codes`, `permissions`, `authorization_revision` and `login_email`.
- `POST /internal/v1/auth/staff/authorization/roles/grant` and `POST /internal/v1/auth/staff/authorization/roles/revoke` perform revision-checked, idempotent role commands.

Role-command JSON uses `api_version=1`, `actor_staff_id`, `expected_authorization_revision`, `target_staff_id`, `role_code`, `idempotency_key`, `request_id` and `correlation_id`. Requests also carry `X-Contract-Version: 1`, `X-Internal-Service-Token`, `Idempotency-Key`, `X-Request-ID` and `X-Correlation-ID`. HTTP 409/412 map to the typed authorization-revision conflict; 401/403 deny; unavailable or invalid Auth responses fail closed.

Auth independently checks active administrator authority before sensitive mutations and remains the only writer of credentials, authoritative roles, account status, MFA and sessions. User stores only its business profile and a non-authoritative projection of Auth-issued authorization state. Session-bound CSRF proof remains a separate security improvement; do not solve it by sharing Auth session internals or trusting caller-supplied actor IDs.

### Lessons Service (dependency; not yet implemented in the target service)

- `POST /internal/v1/lessons/privacy/export`, body `{"student_id":123}`, response `{"data":{...}}`
- `POST /internal/v1/lessons/privacy/delete`, body `{"student_id":123}`
- `GET /internal/v1/lessons/students/{studentID}/cabinet`, response matching StudentCabinet JSON
- `POST /internal/v1/lessons/students/progress/summary`, body `{"student_ids":[123,456]}`, response `{"students":[{"student_id":123,"total_enrollments":1,"in_progress_enrollments":1,"completed_enrollments":0}]}`

Until Lessons implements these endpoints, privacy export/delete, cabinet lookup and student-list learning progress enrichment return 503. User Service does not access Lessons database. Course/lesson title enrichment for staff notification templates also needs a Lessons-owned HTTP projection; User Service SQL no longer joins those tables.

## PostgreSQL ownership, roles and runtime

User migrations create objects only in schema `user`. The `user_owner` role owns the schema, tables, views, sequences, functions and triggers. The application connects through exactly one pool as `user_runtime`: `NOSUPERUSER NOBYPASSRLS`, not an object owner, no schema CREATE privilege, and no USAGE on `auth` or `lessons`. The User container receives only `DATABASE_PASSWORD`; the separate `user_system` credential is held in its own Docker secret volume and is not mounted into User Service. User code never opens a privileged or second PostgreSQL pool.

The Auth compatibility views `user.staff_accounts`, `user.staff_roles` and `user.staff_role_assignments` are `security_invoker` and read-only. They are projections over `user.staff_profiles` and `user.staff_authorization_projection`; they are not authoritative Auth tables. Auth owns role assignments and effective authorization. User may update its projection only from a trusted Auth response/event under signed service context. Sensitive role changes always call Auth and use the expected authorization revision.

### Signed RLS Context and transactions

Every protected database operation uses the single signed `DatabaseExecutor` over `user_runtime`. The executor begins a PostgreSQL transaction, reads `txid_current()` and `pg_backend_pid()`, signs the claims with the Platform HMAC key and installs `app.rls_context` transaction-locally. The Platform verifier rejects unsigned/forged tokens and checks caller, schema, resource, action, expiry, transaction and backend binding. Student identity, Auth actor ID/revision and service context are distinct claims. Service context is used only by internal User operations after upstream authentication/business authorization; it is not a second role and does not bypass RLS.

A repository operation that needs multiple statements starts one transaction with `DatabaseExecutor.BeginTx` and passes that `pgx.Tx` to transaction-scoped helpers. Helpers do not start nested transactions. No query falls back to `public`, Auth or Lessons schemas. Repository SQL uses the User schema explicitly.

### Migration order and verification state

The global order for this slice is `000001` Platform security foundation, then User migrations `020000`, `020001`, `020002` and `020003`. Migration 020002 adds same-conversation foreign keys and the delivery guard trigger; 020003 scopes Auth projection reads to the current actor or signed service context and removes indirect assignment-policy recursion. The registry records reservations and does not imply application. No migration is reported as applied until the PostgreSQL 18 integration workflow confirms it.

### Cross-service access

- Auth-owned credentials, account state and authoritative roles are accessed only through Auth HTTP contracts. User has no SQL usage privilege on `auth`.
- Lessons-owned courses, lessons, answers, reviews and progress are accessed only through Lessons HTTP contracts. User has no SQL usage privilege on `lessons`.
- User owns students, business profiles, Telegram bindings, curator assignments, conversations, notification records and audit records.
- There is no shared application credential, cross-schema write, or User-side substitute implementation of the Auth authorization endpoints.

### Configuration and operational requirements

Required database settings: `DATABASE_HOST`, `DATABASE_NAME`, `DATABASE_USER=user_runtime`, `DATABASE_PASSWORD`, `PLATFORM_CONTEXT_HMAC_KEY_FILE` and `PLATFORM_CONTEXT_KEY_ID_FILE`. `STAFF_REFERRAL_HMAC_KEY` must decode to 32 bytes. Internal peer credentials (`USER_TOKEN_LESSONS`, `USER_TOKEN_LESSONS_BOT`, `USER_TOKEN_NOTIFICATIONS_BOT`, `AUTH_SERVICE_TOKEN`, `LESSONS_SERVICE_TOKEN`) must be strong and unique.

Optional settings include `USER_SERVICE_HTTP_ADDR` (default `:8082`), `AUTH_SERVICE_URL`, `LESSONS_SERVICE_URL`, `DATABASE_PORT`, `DATABASE_SSLMODE`, pool sizes, `COOKIE_SECURE` and trusted proxy CIDRs. There are deliberately no `DATABASE_SYSTEM_USER` or `DATABASE_SYSTEM_PASSWORD_FILE` settings.

PostgreSQL 18 integration, Go tests, `go vet`, `go build` and Compose validation must be run in the repository CI/deployment environment with Go 1.27, module access, provisioned test roles/secrets and a disposable PostgreSQL 18 instance. A reserved migration is not considered applied based on static inspection alone.


## Initial administrator

Set `BOOTSTRAP_ADMIN_EMAIL` and `BOOTSTRAP_ADMIN_PASSWORD` in the deployment
`.env` file before the first Compose startup. User Service asks Auth to create
the first administrator only when no administrator-role assignment has ever
existed in Auth. Existing inactive staff accounts, curators or other non-admin
staff do not block first-admin setup. Auth never promotes an existing account:
the configured email must be unused, otherwise bootstrap returns a conflict.

Auth stores the password using the same PBKDF2-HMAC-SHA256 hash as other staff
credentials and assigns the `administrator` role in the same transaction. The
supplied password remains the initial login password. User Service then creates
the User-owned staff profile and authorization projection using its signed
service RLS context. The bootstrap is idempotent: subsequent restarts do not
replace the password or create another administrator. Any historical
administrator-role assignment permanently closes automatic bootstrap, even if
the account is later disabled or its role is revoked; recovery must be explicit
and audited.
Keep these values out of source control and use a strong password in production.
