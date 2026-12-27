# User Service

Module: `github.com/Quantum103/Tele_arch/user-service`

User Service owns student and staff profiles, local staff roles, curator assignments, standard staff referrals, Telegram bindings, conversations/messages, staff notification preferences/history/events, and user-owned privacy records.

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
| GET | `/api/v1/staff/admin/staff` | Read staff profiles and locally-owned role assignments; Auth-only fields are omitted |
| GET | `/api/v1/staff/admin/students` | Admin student list with Lessons progress enrichment |
| GET | `/api/v1/staff/admin/audit-events` | Read staff audit metadata with cursor pagination |
| PUT | `/api/v1/staff/admin/students/{studentID}/curator` | Atomically assign or transfer curator |
| DELETE | `/api/v1/staff/admin/students/{studentID}/curator` | End current curator assignment |
| POST | `/api/v1/staff/admin/staff/{staffID}/roles` | Grant `curator` or `administrator` role |
| DELETE | `/api/v1/staff/admin/staff/{staffID}/roles/{roleCode}` | Revoke local role assignment |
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

Staff account creation, deactivation/status changes, password reset and MFA reset still require Auth Service internal management contracts. The original related public paths fail closed with HTTP 503 rather than persisting credentials or MFA/session rows in User Service.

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

### Auth Service (already implemented)

- `POST /internal/v1/auth/session/validate` with `{"session_token":"..."}`
- `POST /internal/v1/auth/miniapp/session/validate` with `{"session_token":"...","init_data":"..."}`
- `POST /internal/v1/auth/miniapp/sessions/revoke-user` with `{"telegram_id":123}`

All require `X-Internal-Service-Token`. Auth staff-management endpoints for create/deactivate/password/MFA operations and session-bound CSRF verification are still required.

### Lessons Service (dependency; not yet implemented in the target service)

- `POST /internal/v1/lessons/privacy/export`, body `{"student_id":123}`, response `{"data":{...}}`
- `POST /internal/v1/lessons/privacy/delete`, body `{"student_id":123}`
- `GET /internal/v1/lessons/students/{studentID}/cabinet`, response matching StudentCabinet JSON
- `POST /internal/v1/lessons/students/progress/summary`, body `{"student_ids":[123,456]}`, response `{"students":[{"student_id":123,"total_enrollments":1,"in_progress_enrollments":1,"completed_enrollments":0}]}`

Until Lessons implements these endpoints, privacy export/delete, cabinet lookup and student-list learning progress enrichment return 503. User Service does not access Lessons database. Course/lesson title enrichment for staff notification templates also needs a Lessons-owned HTTP projection; User Service SQL no longer joins those tables.

## Configuration and runtime

Required: `INTERNAL_SERVICE_TOKEN`, `DATABASE_HOST`, `DATABASE_NAME`, `DATABASE_USER=bible_runtime`, `DATABASE_PASSWORD`, `DATABASE_SYSTEM_PASSWORD`, and `STAFF_REFERRAL_HMAC_KEY` (base64-encoded 32-byte key).

Optional: `USER_SERVICE_HTTP_ADDR` (default `:8082`), `AUTH_SERVICE_URL` (default `http://auth-service:8081`), `LESSONS_SERVICE_URL`, `TELEGRAM_BOT_USERNAME`, `DATABASE_PORT`, `DATABASE_SSLMODE`, pool sizes, `COOKIE_SECURE`, and trusted proxy CIDRs.

The process opens independent runtime and trusted system PostgreSQL pools, exposes liveness/readiness endpoints and gracefully shuts down on SIGINT/SIGTERM. Rate limiting is process-local; multi-replica deployments should add a shared limiter.

No source `*_test.go`, SQL migrations/schema, database dumps or PostgreSQL deployment files were copied. The owning integration must provision User Service tables/roles separately. Go build and tests require Go 1.27.0, module access, provisioned database schema, and reachable Auth/Lessons services.
