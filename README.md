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

Each Go service is a separate module. The root `go.work` also includes the standalone `db/migrate` module; CI and the migration Docker build compile it independently with `GOWORK=off`. PostgreSQL is provisioned by Compose with persistent data and service-scoped credentials. The migration engine is separate infrastructure and is deliberately not wired as an application startup dependency yet. The database currently contains the bootstrap roles and can host the migration history table, but application schemas, domain tables, table grants and RLS policies are separate future migrations.

## First-run administrator

Set these two values in the local `.env` file before the first application start:

```dotenv
INITIAL_ADMIN_EMAIL=admin@example.com
INITIAL_ADMIN_PASSWORD=replace-with-a-strong-password
```

Auth Service creates an active account with the `administrator` role only when the
Auth database has no administrator-role assignment. The password is stored as the
existing PBKDF2-HMAC-SHA256 hash; the plaintext value is never written to PostgreSQL
or logged. On the first login, the administrator must complete MFA enrollment.

The bootstrap is idempotent: later starts do not replace the password, reactivate an
account, or promote another account, even when the values in `.env` change. Once the
first administrator has been created, the two variables can be cleared from `.env`.
If the Auth database has no administrator and the variables are missing, Auth Service
fails startup with an explicit configuration error rather than exposing an installation
without an administrator. Keep `.env` private and never commit real credentials.

## Merged migration branches

The nine service-migration branches listed below were merged into the `migration/integration` ancestry with merge commits (no squash and no force push). This finalization work is carried out separately on `migration/integration-fixes`; `main` remains untouched.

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

The intended public path is **browser / Telegram Web → Nginx → Gateway → owning service**. Compose publishes only Nginx on loopback; service and Redis ports are not published to the host. The service and Redis Docker networks are internal. Gateway strips any browser-supplied `X-Internal-Service-Token` and never injects an internal service credential into public proxy requests. Internal peer authentication uses distinct, per-caller credentials and route-level allowlists at the owning service. Gateway does not route `/internal/` paths. Nginx rejects `/internal/`, `/api/internal/` and public `/health/ready`.

The Gateway route inventory is in [gateway/API_INVENTORY.md](gateway/API_INVENTORY.md). It documents the source public routes and expected owner. A route being present in that inventory or matched by a Gateway prefix is **not** proof that its destination handler is implemented or contract-compatible.

## Release blockers found during integration review

1. **Deployment configuration had several wiring and isolation gaps.** The current deployment files now explicitly configure the User-to-Lessons client URL, the Gateway's trusted Nginx peer, and a required Lessons public Origin. The edge Docker network is internal, so Nginx/Gateway do not gain general outbound access through that ingress network; only services attached to `egress_net` can reach external PostgreSQL/Telegram endpoints. The service-specific PostgreSQL variables are now documented in `deploy/README.md`. These settings still require a real deployment with persistent Compose database/secret volumes, actual application secrets, the correct public Origin, and the real host TLS proxy to validate at runtime.

2. **Inter-service HTTP contracts have been statically reconciled; runtime contract tests remain pending CI execution.** The current route tables contain the paths used by Lessons Bot under User Service `/internal/v1/users/...` and Lessons `/internal/v1/catalog/...` plus the student learning routes. Notifications Bot's staff-event and conversation-delivery outbox paths are registered in User Service, and both claim payloads accept the supplied `worker_id`, lease and channel fields. The importDOCX `POST /internal/v1/lessons/courses/{courseID}/authoring/import-draft` path and response wrapper are registered and match the client DTO. The Task 3 review did find a DOCX CSRF integration defect: importDOCX previously expected a `csrf_token_hash` that Auth Service does not return and failed to forward the browser's CSRF header/cookie to Auth. This was corrected by forwarding only `X-CSRF-Token` and `staff_csrf` to Auth's existing session-validation contract; the CSRF hash remains inside Auth Service. Contract regression tests were added.

3. **Staff account lifecycle endpoints are stubs.** User Service explicitly maps `POST /api/v1/staff/admin/staff`, `PATCH /api/v1/staff/admin/staff/{staffID}/status`, `POST .../reset-password`, and `POST .../reset-mfa` to a handler returning HTTP 503 `auth_staff_management_contract_unavailable`. The original `POST /api/v1/staff/referral-link/lesson` endpoint is also absent from the User Service route table (the service only registers GET/POST on `/api/v1/staff/referral-link`). These original public operations are therefore not fully compatible.

4. **WebSocket edge handling is configured but not runtime-verified.** Nginx has an exact location for `GET /api/v1/staff/conversations/events` that forwards `Upgrade` and `Connection`; Gateway's `httputil.ReverseProxy` supports protocol upgrades. The WebSocket handshake still needs an end-to-end test through the host TLS proxy and the deployed User Service.

5. **The forwarded-scheme trust boundary is now wired, but requires runtime verification.** Nginx validates `X-Forwarded-Proto` against `TRUSTED_UPSTREAM_PROXY_CIDR`; Compose passes Gateway the exact Nginx peer as `TRUSTED_PROXY_CIDRS=${DOCKER_NGINX_IPV4}/32`. The real HTTPS Origin/CSRF flow must still be exercised through the host TLS proxy.

6. **Readiness coverage is improved but not runtime-certified.** TASK 6 adds Gateway upstream probes, Auth database/Redis checks, User Service runtime/system database and Auth checks, DOCX dependency checks, and bot checks for Telegram and their service dependencies. The probes are statically wired; the failed pre-step CI runs and unavailable deployment environment mean their live behavior remains unverified.

7. **Streaming and upgraded-connection handling received code-level fixes.** TASK 6 removes the global `WriteTimeout` from the shared streaming runner, bounds upstream connection/header waits in Gateway, and tracks/cleans up User Service WebSockets before shutdown. Long-lived SSE/WebSocket traffic still needs end-to-end testing through the real TLS proxy and Nginx.

## Validation state

The repository contains GitHub Actions workflows for independent Go module test/vet/build, frontend typecheck/production build, and Compose/Docker/Nginx validation. On integration head `ded4e1f793ffe6e8af8545db481ed7730de813d2`, the three workflows reported `failure`; however, their job records contained no steps and no assigned runner, and their logs were unavailable. This is **not** evidence that compilation failed, nor evidence that a build passed.

The Task 7 final validation remains **unverified**: the environment exposes Go `1.23.2` (project target `1.27.0`), Node `22.16.0` (workflow target Node 24), and no Docker CLI. Network DNS also prevented a local private-repository checkout. On the finalization commits, Go, Frontend and Container workflows all ended before their first step with no runner assigned and no logs. This is not a successful build or a confirmed compiler error. See [TASK 7 final integration report](docs/audits/task-7-final-integration.md) for run IDs, exact commits and scope.

Before release, rerun the CI workflows on an available runner and obtain passing results for all modules and production assets. Then fix and test every blocker above, compare the complete public route inventory with live handler registration, and exercise cookies, CSRF, MFA, JSON/error status parity, multipart DOCX and Mini App authentication end-to-end through Nginx and Gateway.

## Deployment boundary

Compose now starts PostgreSQL on a private database network with a persistent `postgres_data` volume. A one-shot initializer creates unique role credentials and stores them in persistent, service-scoped named volumes; the PostgreSQL bootstrap creates the six scoped roles. The dedicated `tele_arch_migrator` is `NOSUPERUSER NOBYPASSRLS` and receives only the DDL privileges required by the migration engine. No PostgreSQL host port is published. See [PostgreSQL bootstrap](docs/database/postgresql-bootstrap.md) and [migration engine](docs/database/migrations.md).

This is only the database infrastructure foundation. `db/migrations/` currently contains no domain migrations: Auth, User and Lessons schemas/tables, application table grants and RLS policies have not been created. The migration engine is not an automatic Compose dependency; do not treat a healthy PostgreSQL container as proof that the application schema is ready. Redis remains internal to the stack. Set unique application secrets from a secret manager rather than using empty development placeholders in `.env.example`.

## Promotion policy

`migration/integration` is the integration workspace. Do not promote it to `main` until all release blockers are resolved, CI actually executes and passes, runtime dependencies are correctly configured, and the expected current `main` SHA is checked immediately before a non-force fast-forward/merge.


## TASK 5 — architecture and security audit

The static architecture/security review and changes are recorded in [docs/audits/task-5-architecture-security.md](docs/audits/task-5-architecture-security.md). The branch introduces peer-specific internal credentials, route-level caller ACLs, service-specific PostgreSQL role identity checks, and transaction-local RLS context tests. The PostgreSQL bootstrap now creates scoped roles and grants only the dedicated migration identity the DDL rights needed for the migration history table and future schema creation. This is **not** a production security certification: domain DDL, application table grants, RLS policies and signed RLS context still need their own migrations and live PostgreSQL integration tests; Auth and User still share staff identity/role tables.


## TASK 6 — runtime and resilience audit

The runtime audit and changes are recorded in [docs/audits/task-6-runtime.md](docs/audits/task-6-runtime.md). It adds bounded service and Telegram worker shutdown, dependency-aware readiness checks, Redis/PostgreSQL failure tests, upstream HTTP transport limits, and explicit cleanup of upgraded WebSocket connections. The report records all added tests as **not executed** and GitHub Actions as failing before workflow steps; it does not claim successful builds or runtime tests. Remaining limitations include at-least-once Telegram delivery, lack of full-stack chaos/E2E tests, and incomplete readiness/SLO observability.


## TASK 7 — final integration and production readiness

The final integration commit is `ffa9304e5f172b8e3922343b066df8ccaeb611eb`; the subsequent CI workflow hardening commit is `eefed66740a7b3d497e3087c18a95056dfa7932a`. TASK 1–6 audit ancestry is retained in `migration/integration-fixes`, and `main` was not changed. The system is **not production-ready**: build workflows did not execute, business E2E tests remain pending, PostgreSQL provisioning/migrations are external, and public staff-management/referral compatibility gaps remain. See [docs/audits/task-7-final-integration.md](docs/audits/task-7-final-integration.md).
