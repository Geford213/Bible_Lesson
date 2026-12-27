# TASK 3 — Inter-Service HTTP Contract Audit

Date: 2026-12-27  
Repository: `Quantum103/Tele_arch`  
Working branch: `audit/task-3-service-contracts`  
Base commit: `9bb048b2844cba251a29ea4b704ca0d22be4c17e`

## Scope

Reviewed outgoing HTTP clients, internal route registrations, request/response structs and service-auth middleware for:

- Lessons Bot → User Service and Lessons Service;
- Notifications Bot → User Service (staff event notifications, staff Telegram settings, Telegram update receipts);
- Notifications Bot → User Service conversation-delivery outbox;
- importDOCX → Auth Service and Lessons Service;
- Lessons Service → Auth Service, User Service and notification persistence;
- User Service → Auth Service and Lessons Service.

The audit compared actual paths and methods, strict JSON decoding, JSON tags, response wrappers, internal token propagation, CSRF/session forwarding and redirect handling.

## Contract map and result

### Lessons Bot → User Service

The User Service route table registers the paths used by the bot, including:

| Method | Client path | Registered owner route | Result |
| --- | --- | --- | --- |
| POST | `/internal/v1/users/students/ensure` | `POST /internal/v1/users/students/ensure` | Match |
| POST | `/internal/v1/users/students/{studentID}/curator/ensure` | same path | Match |
| POST | `/internal/v1/users/students/referrals/redeem` | same path | Match |
| POST | `/internal/v1/users/students/referrals/lesson-redeem` | same path | Match |
| POST | `/internal/v1/users/students/{studentID}/conversation/messages` | same path | Match |
| GET | `/internal/v1/users/students/{studentID}/conversation` | same path | Match |
| GET | `/internal/v1/users/students/{studentID}/conversation/messages` | same path | Match |
| POST | `/internal/v1/users/students/{studentID}/conversations/{conversationID}/read` | same path | Match |
| POST | `/internal/v1/users/conversation-deliveries/student/claim` | same path | Match |
| POST | `/internal/v1/users/conversation-deliveries/student/{deliveryID}/authorize` | same path | Match |
| POST | `/internal/v1/users/conversation-deliveries/student/{deliveryID}/sent` | same path | Match |
| POST | `/internal/v1/users/conversation-deliveries/student/{deliveryID}/retry` | same path | Match |
| POST | `/internal/v1/users/conversation-deliveries/student/{deliveryID}/failed` | same path | Match |
| POST | `/internal/v1/users/conversation-deliveries/student/{deliveryID}/defer` | same path | Match |
| POST | `/internal/v1/users/conversation-deliveries/student/{deliveryID}/cancelled` | same path | Match |
| POST | `/internal/v1/users/telegram/update-receipts/claim` | same path | Match |
| POST | `/internal/v1/users/telegram/update-receipts/complete` | same path | Match |
| POST | `/internal/v1/users/telegram/update-receipts/release` | same path | Match |

The student conversation-read response uses `marked_read_count` on both sides. The bot's expected JSON result is not the curator-facing `marked_read` field used by the separate staff conversation handler.

### Lessons Bot → Lessons Service

The bot's catalog calls are registered in `lessons/internal/handlers/internal_compat.go`:

- `GET /internal/v1/catalog/courses`
- `GET /internal/v1/catalog/courses/{courseID}`
- `GET /internal/v1/catalog/course-categories`
- `GET /internal/v1/catalog/courses/{courseID}/lessons`
- `GET /internal/v1/catalog/lessons/{lessonID}`
- `GET /internal/v1/catalog/courses/{courseID}/lessons/{lessonID}`
- the corresponding `/detail` variants.

Student lesson and course operations are also registered under `/internal/v1/students/{studentID}/...`: enrollment start, progress, question open, navigation, current question, answer submission, completion, course enrollment, active course, course lessons, course lesson start and cabinet.

The bot client methods, HTTP methods and paths match those registrations. Catalog list responses are bare arrays, while detail and learning responses are object-shaped; the bot clients decode those shapes accordingly.

### Notifications Bot → User Service

The staff notification client uses these registered paths:

- `GET /internal/v1/users/staff/telegram/{telegramID}`
- `POST /internal/v1/users/staff/telegram/bind`
- `POST /internal/v1/users/staff/{staffID}/notifications/restore`
- `GET/PUT /internal/v1/users/staff/{staffID}/notifications/unread-reminder-interval`
- `POST /internal/v1/users/telegram/update-receipts/{claim,complete,release}`
- `POST /internal/v1/users/staff/event-notifications/claim`
- `POST /internal/v1/users/staff/event-notifications/{eventID}/{authorize,complete,fail}`

The conversation-delivery client calls registered `/internal/v1/users/conversations/delivery-outbox` claim/authorize/complete/fail routes. Both claim handlers accept `worker_id`; conversation claims additionally accept `channels`. The client and server agree on the `delivery` + `lease_token` response envelope. The outbox lease token is the string representation of the attempt number and is decoded/used consistently by the clients and handlers.

The earlier suspicion that the staff-event claim handler rejected `worker_id` was not borne out by the complete route handler: it already accepts and validates that field. No source change was made to this contract; a regression test now covers both outbox claim routes.

### User Service → Auth Service

The client paths and registered Auth routes match:

- `POST /internal/v1/auth/session/validate`
- `POST /internal/v1/auth/miniapp/session/validate`
- `POST /internal/v1/auth/miniapp/sessions/revoke-user`
- `POST /internal/v1/auth/staff/accounts/provision`
- `POST /internal/v1/auth/staff/accounts/{staffID}/password/reset`
- `PATCH /internal/v1/auth/staff/accounts/{staffID}/status`
- `POST /internal/v1/auth/staff/accounts/{staffID}/mfa/reset`

Request and response keys were compared: `session_token`, `init_data`, `telegram_id`, staff ID, account status, temporary password and MFA reset fields align with the server DTOs. Mini App response keys `telegram_id`, first/last name, username and expiry match the client identity projection.

### Lessons Service → Auth and User Service

Lessons uses the same Auth staff-session and Mini App validation endpoints. The User client paths align with registered User Service routes for student lookup, Telegram lookup, learning context, curator assignment, assigned students, learning/review authorization, curator review feedback and dashboard identity statistics.

The student cabinet response fields and tags match on both sides:
`registered_at`, `completed_courses`, `completed_lessons`, `unread_conversation_messages` and `courses`, with matching per-course keys.

The progress summary envelope is `{"students":[...]}`. The User and Lessons nested active-course projections have matching JSON keys, including course enrollment ID, course ID/title, mode/status, lesson counts, submitted answers, pending reviews and revision counts. Their Go type names differ, but the wire contract does not.

Lesson-completion notification uses `POST /internal/v1/users/notifications/lesson-completed` with `student_id`, `lesson_enrollment_id`, and the deterministic `idempotency_key`; User Service registers that path and validates the expected key.

### importDOCX → Lessons Service

The import client sends `POST /internal/v1/lessons/courses/{courseID}/authoring/import-draft`. Lessons registers the same method and path. The import request keys (`title`, `description`, `created_by_staff_id`, question number/prompt/answer type/expected answer, options and Bible passages) are accepted by the Lessons import DTO. The response is HTTP 201 and includes the lesson/course/version IDs, title, position, version number, question count and an empty question projection; the import client validates those fields.

### DOCX → Auth CSRF defect found and fixed

The importer previously called Auth Service with only `session_token`, then expected Auth to return `csrf_token_hash`. Auth's internal session response intentionally does not expose that hash. Therefore the importer computed a digest against a zero-valued field and valid DOCX requests could not pass CSRF validation.

The corrected flow:

1. importDOCX requires exactly one `X-CSRF-Token` header and exactly one `staff_csrf` cookie with matching values and bounded length.
2. It sends the opaque `session_token` in JSON to Auth Service's existing internal validation endpoint.
3. It forwards only the CSRF header and `staff_csrf` cookie alongside the service-to-service token.
4. Auth validates both credentials against the hash stored with the session, using its existing constant-time comparison.
5. The raw browser `staff_session` cookie and CSRF hash are not forwarded or exposed across the service boundary.
6. If the CSRF pair is missing/ambiguous, the importer still validates the opaque session first, preserving the established 401 for invalid sessions; it then fails the operation with 403 `csrf_token_invalid`.

Auth 403 is explicitly mapped by importDOCX to the CSRF error rather than incorrectly becoming a generic 503.

## Redirect credential protection

Internal clients carrying `X-Internal-Service-Token` now stop redirects rather than following them to a different destination:

- importDOCX Auth and Lessons clients;
- Lessons Auth/User and Notification clients;
- User Service Auth and Lessons clients.

The existing Lessons Bot and Notifications Bot internal HTTP clients already rejected redirects. Injected HTTP clients are cloned before the redirect policy is set where appropriate, so callers' shared client configuration is not mutated.

## Regression tests added

- `importDOCX/internal/client/auth_test.go`: validates session JSON, internal service token, CSRF header and cookie forwarding, absence of the raw session cookie, optional empty-CSRF validation mode, and redirect rejection.
- `importDOCX/internal/client/lessons_test.go`: validates import path/method, request DTO, 201 response DTO and redirect rejection.
- `importDOCX/internal/handlers/csrf_test.go`: validates exactly-one matching CSRF header/cookie behavior, including missing, duplicate and mismatched credentials.
- `importDOCX/internal/handlers/docx_test.go`: verifies the administrator authorization boundary forwards the CSRF proof to Auth and not the raw session cookie.
- `user-service/internal/httpapi/interservice_contract_test.go`: covers both Notifications Bot outbox claim requests through the actual User Service route table and internal-token middleware.
- `lessons/internal/clients/redirect_test.go`: verifies Auth, User and notification clients stop redirects without mutating the caller-owned HTTP client.
- `user-service/internal/clients/auth/redirect_test.go` and `user-service/internal/clients/lessons/redirect_test.go`: verify redirect rejection for both User Service internal clients.

## Validation state and limitations

This review statically compared current clients and route registrations. The test files were added but **could not be executed in this session**.

The repository's GitHub Actions runner problem persists: on earlier audit commits GitHub reported `runner_id=0`, empty runner names and zero steps; the job log endpoint returned `BlobNotFound`. Local Go/Node/Docker execution is also not available in the current environment. Accordingly, no test, compile or runtime success is claimed here.

Before promotion, run the Go module matrix with Go 1.27.0, execute the frontend/container workflows, and verify the full DOCX Auth → Lessons flow behind the deployed Gateway/Nginx TLS edge.

## Status

- Static route/method/DTO audit: completed for the listed critical service-to-service flows.
- Confirmed route/DTO mismatch: DOCX CSRF session-validation contract; fixed.
- Internal redirect credential leakage risk: mitigated in the listed clients.
- Contract/security regression tests: added, execution pending working CI runners.
- Production readiness: **not established**.
- `main` was not changed.
