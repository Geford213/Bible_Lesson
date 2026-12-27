# Tele_arch — microservice integration

> **Integration status: incomplete; not production-ready.**  
> The nine migration branches listed below are merged into `migration/integration`. The current source tree still has unresolved inter-service contract, configuration, and edge-proxy issues. Do not deploy this snapshot or merge it to `main` until the release blockers are closed and the validation matrix passes.

## Service layout

| Module / process | Ownership |
| --- | --- |
| `gateway` | Public HTTP ingress; routes public API requests to owning services. |
| `auth-service` | Staff authentication, MFA, staff sessions, Mini App sessions and authentication persistence. |
| `user-service` | Student/staff profiles, assignments, referrals, conversations and staff Telegram preferences. |
| `lessons` | Course catalogue and authoring, learning progress, answer review and Bible content. |
| `lessons_bot` | Student-facing Telegram bot; intended to use User and Lessons HTTP APIs. |
| `notifications_bot` | Staff Telegram bot and notification workers; intended to use User and conversation-delivery HTTP APIs. |
| `importDOCX` | DOCX preview and import orchestration; intended to submit imported drafts to Lessons over HTTP. |
| `shared` | Small shared transport and runtime primitives; not a shared business/data layer. |
| `web` | React/Vite staff frontend and Mini App assets. |
| `deploy`, `nginx`, `docker-compose.yml` | Container build, private service networks, edge reverse proxy and runtime configuration. |

Each Go service is a separate module. The root `go.work` is for local development; CI is configured to build modules independently with `GOWORK=off`. PostgreSQL provisioning, schema installation, SQL migrations and role bootstrap are intentionally outside this integration.

## Merged migration branches

All branches were based on `bae95d3a7868ab60f6f4f0269d0dd3423a55deaa` and were merged into this branch using merge commits (no squash and no force push).

| Branch | Source head SHA | Integration merge SHA |
| --- | --- | --- |
| `migration/auth-persistence` | `2cd7bdbeb098bcc368fa7814b56e1c536769f480` | `110781be484e17f8157cc61c5a438215688af183` |
| `migration/user-service` | `6e22744c7a14e935c1cf6720b8c4cfd5e49f8802` | `0ee2e5f0aeb4cd6e74834f5bc91ba33c74d8e622` |
| `migration/lessons` | `1c20e4b15228a8a8002b4b7fee72d8d2501e880f` | `1e9bed15d2372f1f50dbf757cca72af1ca34b20d` |
| `migration/lessons-bot` | `ee8689973b75870c2ad45516014a2fbbf50bb156` | `9071afdf7c1a559a1735aed18e5b48e622d6f8a7` |
| `migration/notifications-bot` | `cab4454e4363576be3e6eb4bce8fd649433d1ad6` | `29e9bd593c40863d658729ebf279b655402f9e88` |
| `migration/import-docx` | `3ba7fe861f305098bb769c8b1b30818ed1d2eb4f` | `27587b3b46608acdf4537c99b660927859a58b49` |
| `migration/frontend` | `2964cea40aecd6c8eaf5d5175641eca1cfd6b89f` | `dc7fa568d882a0d11e7e4d0a14b0db1873b09866` |
| `migration/gateway` | `f5d828d60d34516b0fb2667146c703ca859706c9` | `67c4e1c5e938ad3835084545d2845b36cb704f4e` |
| `migration/deployment` | `e0f750d61441355ee81e9b4b667acc26a10f1de7` | `ded4e1f793ffe6e8af8545db481ed7730de813d2` |

## Public ingress and security boundaries

The intended public path is **browser / Telegram Web → Nginx → Gateway → owning service**. Compose publishes only Nginx on loopback; service and Redis ports are not published to the host. The service and Redis Docker networks are internal. Gateway overwrites `X-Internal-Service-Token` on proxied public requests and does not route `/internal/` paths. Nginx rejects `/internal/`, `/api/internal/` and public `/health/ready`.

The Gateway route inventory is in [gateway/API_INVENTORY.md](gateway/API_INVENTORY.md). It documents the source public routes and expected owner. A route being present in that inventory or matched by a Gateway prefix is **not** proof that its destination handler is implemented or contract-compatible.

## Release blockers found during integration review

1. **Runtime environment is not wired to service configuration.** Compose passes a generic `DATABASE_URL` to Auth, User and Lessons, but their loaders consume different names and shapes:
   - Auth reads `AUTH_DATABASE_URL`, not Compose's `DATABASE_URL`.
   - User requires `DATABASE_HOST`, `DATABASE_NAME`, `DATABASE_USER`, `DATABASE_PASSWORD`, a distinct `DATABASE_SYSTEM_PASSWORD`, and `STAFF_REFERRAL_HMAC_KEY`; Compose does not provide these.
   - Lessons requires `LESSONS_DATABASE_URL`, `LESSONS_SYSTEM_DATABASE_URL`, `USER_SERVICE_URL`, `NOTIFICATIONS_SERVICE_URL`, and `LESSONS_PUBLIC_ORIGIN`; Compose does not provide all of them.
   - Lessons Bot requires `USER_SERVICE_URL` and `LESSONS_SERVICE_URL`; Compose supplies neither.
   - Notifications Bot requires `USER_SERVICE_BASE_URL` and `CONVERSATIONS_SERVICE_BASE_URL`; Compose supplies neither. No separate conversation-delivery service is defined in Compose.

2. **The internal HTTP paths used by the bots do not match the owning services' registered routes.**
   - Lessons Bot calls User Service paths such as `/internal/v1/students/telegram/ensure` and `/internal/v1/referrals/assignments`; User Service currently registers its internal routes under `/internal/v1/users/...`.
   - Lessons Bot calls Lessons paths under `/internal/v1/catalog/...` and `/internal/v1/students/...`; Lessons currently mounts its bot-facing internal handler under `/internal/v1/lessons-bot/...`.
   - Notifications Bot calls `/internal/v1/conversations/delivery-outbox/...`; there is no matching registered owner route or deployed conversation service in the integrated tree.
   - importDOCX calls `POST /internal/v1/lessons/courses/{courseID}/authoring/import-draft`; Lessons does not currently register this import-authoring endpoint (its visible internal bot routes are under `/internal/v1/lessons-bot/...`).

   These calls will not become functional merely by sharing a network or service token. The matching HTTP handlers, request/response DTOs, service authentication, and integration tests must be implemented together.

3. **Staff account lifecycle endpoints are stubs.** User Service explicitly maps `POST /api/v1/staff/admin/staff`, `PATCH /api/v1/staff/admin/staff/{staffID}/status`, `POST .../reset-password`, and `POST .../reset-mfa` to a handler returning HTTP 503 `auth_staff_management_contract_unavailable`. The original `POST /api/v1/staff/referral-link/lesson` endpoint is also absent from the User Service route table (the service only registers GET/POST on `/api/v1/staff/referral-link`). These original public operations are therefore not fully compatible.

4. **WebSocket proxying is broken for the conversation events route.** The source API inventory identifies `GET /api/v1/staff/conversations/events` as a WebSocket endpoint. The exact Nginx location currently overrides the general API proxy and clears the `Connection` header without forwarding `Upgrade`; this prevents the WebSocket handshake.

5. **The public scheme can be lost at Gateway.** Nginx validates and forwards `X-Forwarded-Proto`, but Gateway's proxy director replaces it using its own inbound `req.TLS` state. Nginx connects to Gateway over private HTTP, so a public HTTPS request can be forwarded internally as `http`. This needs a narrowly trusted edge-forwarding contract and Origin/CSRF tests through the TLS proxy.

6. **Readiness checks are uneven.** Auth and the bots perform dependency checks. User Service readiness only checks that an Auth client object exists, not that Auth or its database is reachable. Lessons readiness checks its database pool but does not check all configured Auth/User/notification dependencies. Readiness must reflect the dependencies required to serve traffic.

7. **Streaming timeout policy needs alignment.** `shared/pkg/servicehttp.Run` currently sets a 30-second `WriteTimeout`. This is incompatible with any endpoint expected to keep a streaming HTTP response open for longer. WebSocket connections are a separate upgraded-connection case and must be tested through Nginx.

## Validation state

The repository contains GitHub Actions workflows for independent Go module test/vet/build, frontend typecheck/production build, and Compose/Docker/Nginx validation. On integration head `ded4e1f793ffe6e8af8545db481ed7730de813d2`, the three workflows reported `failure`; however, their job records contained no steps and no assigned runner, and their logs were unavailable. This is **not** evidence that compilation failed, nor evidence that a build passed.

The available execution environment for this review had Go `1.23.2` (the modules declare Go `1.27.0`), Node `22.16.0` (the frontend workflow declares Node 24), and no Docker CLI. Network DNS prevented cloning the private repository locally. Therefore none of the requested local `go build ./...`, frontend production build, `docker compose config`, Docker image builds, or live Nginx validation could be completed here. The nine Go modules and frontend remain **unverified**.

Before release, rerun the CI workflows on an available runner and obtain passing results for all modules and production assets. Then fix and test every blocker above, compare the complete public route inventory with live handler registration, and exercise cookies, CSRF, MFA, JSON/error status parity, multipart DOCX and Mini App authentication end-to-end through Nginx and Gateway.

## Deployment boundary

PostgreSQL is external to this Compose stack by design. Provide the required databases, roles, grants, schema and migrations separately; do not make a DB-backed service report ready before its real dependencies are available. Redis is internal to the stack and used by Auth / importDOCX. Set unique production secrets from a secret manager rather than using the empty development placeholders in `.env.example`.

## Promotion policy

`migration/integration` is the integration workspace. Do not promote it to `main` until all release blockers are resolved, CI actually executes and passes, runtime dependencies are correctly configured, and the expected current `main` SHA is checked immediately before a non-force fast-forward/merge.
