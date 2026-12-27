# TASK 5 — Microservice Architecture Boundaries and Security Audit

Date: 2026-12-27  
Repository: `Quantum103/Tele_arch`  
Working branch: `audit/task-5-architecture-security`  
Integration base: `bdf0386c8ac990e7639c64bfa4261d14494c8aa2`  
Implementation commits through route ACL/database role checks: `4da1b222b81c6ffa5c0e5e695454bff131b99f26` (this report and final ACL regressions are committed afterward; see final branch HEAD for the audit snapshot).

## Executive result

The audit found material architecture and security gaps. This branch implements concrete controls for service-to-service authentication, route-level caller authorization, public Gateway isolation, and database role identity. It also adds regression tests for those controls and optional PostgreSQL integration tests for transaction-local RLS context cleanup.

**The system is not certified secure or production-ready by this audit.** The repository contains no PostgreSQL DDL, migrations, role bootstrap, grants or RLS policies. Consequently, table-level least privilege, table ownership, actual policy expressions and resistance to forged custom GUC values cannot be fully verified here. Auth and User Service also still share direct access to staff identity/role tables. Those are release-blocking follow-ups, not findings that have been silently marked fixed.

## 1. Git baseline and changes

TASK 3 and TASK 4 were developed on diverged branches from the same integration base. The TASK 5 branch was therefore based on a two-parent integration commit that preserves both audit branches:

- TASK 3 parent: `0813e952c231b3469dfd1a2e99928c76ccf7d2b3`
- TASK 4 parent: `d2eddd4f35ea072121c6db9afd9ce0e8622c3bc8`
- Integration merge commit: `bdf0386c8ac990e7639c64bfa4261d14494c8aa2`

The branch is isolated; `main` was not changed and no merge/PR was performed.

## 2. Component responsibility map

| Component | Intended ownership / role | Database access |
|---|---|---|
| Auth Service | Staff credentials, password lifecycle, MFA, staff sessions, Telegram Mini App authentication sessions | Auth persistence; current code reads staff identity and role data also read by User Service |
| User Service | Student/staff business profiles, curator assignments, referrals, conversations, staff Telegram preferences, notification outboxes and update receipts | User repositories; currently also queries staff identity/role tables that Auth uses |
| Lessons Service | Course/catalogue authoring, lessons, learning enrolments/progress, answers/reviews, Bible content and learning privacy | Lessons runtime and system pools |
| Lessons Bot | Student Telegram interaction, navigation, answer submission and student delivery worker | No direct PostgreSQL connection; calls User and Lessons HTTP APIs |
| Notifications Bot | Staff Telegram bot, staff preferences and notification/conversation outbox workers | No direct PostgreSQL connection; calls User Service HTTP APIs |
| importDOCX | DOCX parsing/validation and draft-import orchestration | No direct PostgreSQL connection; Redis limiter plus Auth/Lessons HTTP APIs |
| API Gateway | Public route matching and transparent proxying only | No database connection |
| Frontend | Staff UI and Telegram Mini App assets; same-origin requests through Nginx/Gateway | No direct database or internal service credentials |
| shared | Transport, health and internal-auth primitives only | No database connection |

The service module manifests declare `shared` as the only local cross-module dependency; none declares another service module as a direct `require`. The application command entry points and clients reviewed express runtime service calls through HTTP contracts. This manifest/entry-point check is not a substitute for an exhaustive generated import-graph build. The `shared` module contains technical transport primitives rather than domain models.

## 3. Runtime dependency map

| Caller | Owner/service called | Purpose |
|---|---|---|
| Gateway | Auth, User, Lessons, importDOCX | Public API routing |
| User Service | Auth Service | Staff session validation and credential lifecycle |
| User Service | Lessons Service | Published lesson referral metadata, learning aggregates, cabinet and learning privacy |
| Lessons Service | Auth Service | Staff and Mini App session validation |
| Lessons Service | User Service | Student identity/context, curator authorization, dashboard identity and notification persistence |
| Lessons Bot | User Service | Student registration, referrals, conversation, Telegram receipts and student delivery |
| Lessons Bot | Lessons Service | Catalog and student learning operations |
| Notifications Bot | User Service | Staff Telegram/settings, notification event and conversation delivery outboxes |
| importDOCX | Auth Service | Validate staff session and CSRF proof |
| importDOCX | Lessons Service | Create imported lesson drafts |
| Frontend | Nginx → Gateway → owning service | Public application API |

**Architecture risk:** User Service and Lessons Service call each other. This is a runtime dependency cycle. The calls are HTTP-boundary calls rather than direct package imports, but the cycle complicates independent deployability, failure isolation and readiness. It was not mass-refactored because removing it requires redesigning ownership of student learning aggregates, referral metadata and privacy operations.

## 4. Database ownership map

### Logical ownership observed in repositories

| Table family | Intended owner | Current observation |
|---|---|---|
| `staff_sessions`, `staff_mfa_challenges`, `staff_mfa_recovery_codes`, `staff_mfa_device_rotations` | Auth Service | Auth repository owns authentication/session/MFA operations |
| `staff_accounts`, `staff_roles`, `staff_role_assignments` | **Shared/ambiguous today** | Auth reads identity/roles for authentication; User Service directly reads and mutates accounts/roles for staff management |
| `audit_events` | **Shared/ambiguous today** | Both Auth and User repository code write/read this table family |
| `students`, `student_curator_assignments` | User Service | User repositories own profiles and curator assignments |
| `conversations`, `conversation_messages`, participants/reads/delivery state | User Service | User repositories own conversations and delivery outboxes |
| staff Telegram, notification preferences, event notification outbox, Telegram update receipts and referral codes | User Service | User repositories own these tables |
| courses, categories, lessons, versions, questions and question options/criteria | Lessons Service | Lessons repositories own catalogue and authoring |
| lesson/course enrolments, student answers, answer attempts and reviews | Lessons Service | Lessons repositories own learning state and review |
| Bible books/chapters/passages and associated lesson content | Lessons Service | Lessons repositories own content |

The table map is based on repository SQL references and service composition, not on PostgreSQL catalogs. **Actual ownership/ACL state in a live database remains unverified.**

### Confirmed database boundary violation

User Service has SQL repositories that directly query/update `staff_accounts`, `staff_roles` and `staff_role_assignments`. Auth Service uses those same tables for credential/session identity. User Service also accesses `audit_events`, which Auth uses. The current schema therefore does not cleanly follow the service ownership shown in the README.

This is not fixed by HTTP peer authentication alone. A compromised service role with table grants could bypass the HTTP boundary and issue direct SQL. A proper fix requires an explicit schema/data ownership decision and migrations, for example moving Auth-owned credential/authentication fields behind Auth-owned persistence and exposing only the necessary staff-profile/role contract to User Service. No such schema migration is present, so this audit records the issue instead of inventing a migration that could lose or mis-map production data.

### Service-specific PostgreSQL roles added

Startup/readiness now requires separate database identities:

| Service/pool | Required role | `rolsuper` | `rolbypassrls` |
|---|---|---:|---:|
| Auth runtime | `auth_runtime` | false | false |
| User runtime | `user_runtime` | false | false |
| User system | `user_system` | false | true |
| Lessons runtime | `lessons_runtime` | false | false |
| Lessons system | `lessons_system` | false | true |

User Service's system identity is configured separately from its runtime identity. Lessons verifies the role expected for each DSN. Auth readiness also checks its required schema objects and table privileges.

These checks prevent a deployment from silently reusing the generic `bible_runtime` identity across Auth and User. They verify the connected role and its superuser/RLS-bypass flags; **they do not prove that the external role grants are limited to the intended tables**. Operators must provision these role names, schema ownership, grants and RLS policies externally before the services can become ready.

## 5. RLS and transaction-local context

Both User and Lessons repository scoped-pool implementations:

- default unmarked repository calls to the runtime pool;
- select the system pool only through package-private `withSystemAccess`;
- reject simultaneous student and system scopes;
- apply `app.rls_student_id` and `app.rls_telegram_id` using `set_config(..., true)` inside an explicit transaction;
- commit/rollback that transaction through the scoped Exec/QueryRow/Rows wrapper.

The `true` argument makes the settings transaction-local. Optional PostgreSQL integration tests were added in both service modules. With `TEST_DATABASE_URL` configured, each test pins the pool to one connection, applies student/Telegram context, then checks that the context is empty on that reused connection after both commit and rollback. Without `TEST_DATABASE_URL`, these integration tests skip.

**Important unresolved issue:** custom PostgreSQL GUC values are not signed identities. An application database role can set arbitrary custom GUC values if it can execute SQL. Transaction-local scope prevents context leaking across normal transaction boundaries, but does not prove that a compromised application or SQL-injection path cannot forge an identifier inside its own transaction. No schema/RLS policy DDL or database-side verifier exists in this repository to determine whether the current policies trust these GUCs blindly. Do not treat the current GUC mechanism as cryptographically authenticated.

A signed/verified database context requires a database-side trust boundary (e.g. a protected function/verification secret and policies that consult only verified context), together with reviewed grants that prevent runtime roles from bypassing that verifier. That work remains open until the schema and grants are available.

## 6. Internal API authentication and route isolation

### Previous issue

The pre-audit deployment passed the same `INTERNAL_SERVICE_TOKEN` to Gateway and every service. Possession of this one value authenticated as every internal caller. An internal token did not distinguish Lessons Bot from Notifications Bot or importDOCX.

### Implemented changes

The shared technical package now provides:

- independent peer token validation (at least 32 bytes, no token reuse in a service's configured peer set);
- constant-time token comparison;
- rejection of missing or duplicate `X-Internal-Service-Token` header values;
- authenticated peer name attached to request context;
- method/path allowlists after peer authentication, with 401 for invalid credentials and 403 for a valid peer outside its scope.

Nine independent peer credentials are configured:

| Credential environment variable | Caller → receiver |
|---|---|
| `USER_TOKEN_LESSONS` | User → Lessons |
| `USER_TOKEN_LESSONS_BOT` | Lessons Bot → User |
| `USER_TOKEN_NOTIFICATIONS_BOT` | Notifications Bot → User |
| `LESSONS_TOKEN_USER_SERVICE` | User → Lessons |
| `LESSONS_TOKEN_LESSONS_BOT` | Lessons Bot → Lessons |
| `LESSONS_TOKEN_IMPORTDOCX` | importDOCX → Lessons |
| `AUTH_TOKEN_USER_SERVICE` | User → Auth |
| `AUTH_TOKEN_LESSONS` | Lessons → Auth |
| `AUTH_TOKEN_IMPORTDOCX` | importDOCX → Auth |

The variables are intentionally directional and independently generated; do not reuse token values. Compose fails configuration when a required peer token is empty. The Gateway has no internal token configuration.

### Route-level ACL

- Auth allows only the configured callers for session validation, Mini App validation/revocation and staff lifecycle operations.
- User Service limits Lessons, Lessons Bot and Notifications Bot to distinct registered method/path sets. Student bot credentials do not authorize staff notification/outbox operations; Notifications Bot does not receive student registration/referral/learning operations.
- Lessons limits User to referral metadata, student aggregate/cabinet/privacy operations; importDOCX to the draft import endpoint; Lessons Bot to the bot/catalog/student learning endpoints.
- Gateway rejects `/internal` and `/internal/**` and no longer adds a token to public proxy requests. It strips any incoming browser-supplied `X-Internal-Service-Token` header.
- Nginx separately denies internal namespaces before Gateway.

This reduces blast radius if one caller token is disclosed. It does not replace owner-side authorization checks on the target resource and does not provide mTLS or a hardware-backed service identity.

## 7. Other security controls reviewed

| Area | Static finding |
|---|---|
| JWT | The migrated staff flow uses opaque server-side sessions rather than JWT access/refresh tokens. No public JWT verification flow was identified in the reviewed API path. Do not infer JWT security from the cookie/session implementation. |
| Passwords | Auth Service owns credential persistence and password hashing/service logic. Auth regression tests from TASK 4 remain present; runtime hash configuration and live credentials were not tested in this environment. |
| Sessions/MFA | Opaque server sessions, MFA state, expiry/idle timeout checks and invalidation on password/status/MFA changes are implemented in Auth. |
| CSRF/CORS | Same-origin and double-submit CSRF checks are present for unsafe staff requests; forwarded scheme is trusted only behind configured proxy CIDRs. No wildcard CORS contract is used in the reviewed flow. |
| Rate limiting | Auth uses Redis-backed login/sensitive-action/Mini App limiters; importDOCX uses Redis. User and Lessons have local in-memory request limiters, which are not coordinated across replicas. |
| SQL injection | Repository SQL inspected is predominantly parameterized with pgx placeholders. This was not a complete dynamic SQL-injection penetration test. |
| IDOR/authorization | Staff role middleware and owner-service curator/course/review checks exist. Internal peer ACLs now narrow which service may call which operation. A complete live multi-user IDOR test remains outstanding. |
| Trusted headers | Gateway/Nginx trusted-proxy CIDR logic constrains forwarded scheme/client IP; public Gateway now strips any client-provided internal service token. |
| Frontend secrets | Frontend remains same-origin and does not receive internal service credentials in the reviewed env/build configuration. |
| Redirects | Internal HTTP clients inspected disable redirect following so service credentials are not forwarded to a redirect target. |

## 8. Regression tests added or retained

This branch contains:

- shared peer-token tests: minimum length, token uniqueness, caller identity, unknown/duplicate header rejection and per-caller route allowlist allow/deny cases;
- User Service owner-ACL tests: Lessons, Lessons Bot and Notifications Bot can call only their intended HTTP contracts, with cross-caller denials;
- Lessons owner-ACL tests: User Service and importDOCX remain limited to their narrow API scopes, while bot-owned GET/POST learning operations are allowed only for Lessons Bot;
- Gateway proxy regression updated to assert that a client-supplied internal token is stripped and is not forwarded upstream;
- service role identity tests for wrong/shared role names, unexpected BYPASSRLS, missing BYPASSRLS on system roles and superuser rejection;
- optional PostgreSQL integration tests (both User and Lessons) proving that transaction-local student/Telegram GUC context is cleared after commit and rollback on a single reused pool connection;
- TASK 4 Auth cookie, CSRF, MFA, staff management, referral, DOCX and Gateway tests preserved on the integration base.

The new/retained Go test files have **not** been executed in this environment. The optional GUC tests require a disposable PostgreSQL supplied through `TEST_DATABASE_URL`.

## 9. Validation and limitations

No local Go/Docker build or test commands were executed for this audit. On final code commit `bed44b13531f327012a770eec3303302bd4e344c`, GitHub Actions produced these runs:

| Workflow | Run ID | Result | Runner evidence |
|---|---:|---|---|
| Go modules | `52165052979` | failure before steps | all nine module jobs: `runner_id=0`, empty runner name, `steps=0` |
| Container validation | `52165053049` | failure before steps | `runner_id=0`, empty runner name, `steps=0` |
| Frontend build | `52165053124` | failure before steps | `runner_id=0`, empty runner name, `steps=0` |

These jobs did not execute Go, npm, Docker, Compose or Nginx commands. The failures therefore do not prove source/test failure and do not establish a passing build. Re-run the workflows on a functioning runner before promotion.

Not completed by this audit:

- live PostgreSQL catalog review of owners, grants, memberships, RLS enable/force flags and policy expressions;
- application penetration tests or dynamic SQL injection testing;
- full authenticated two-user IDOR and role-escalation test suite;
- live end-to-end Nginx → Gateway → service calls and peer token rotation;
- external bootstrap/migrations for the five distinct database roles;
- refactor of the shared staff identity/role table ownership;
- signed database context validation for RLS;
- multi-replica rate limit validation.

## 10. Remaining release risks

1. **High — external DB isolation unverified.** Dedicated role identity checks now fail closed, but the repository still has no SQL grants or RLS DDL. Actual table privileges and policies remain unknown until external PostgreSQL provisioning is inspected.
2. **High — shared staff tables.** Auth and User directly access `staff_accounts`, `staff_roles`, `staff_role_assignments` and `audit_events`. Ownership and exact per-service grants must be split/documented; do not claim these tables are currently isolated.
3. **High — unsigned RLS GUC.** Transaction-local context is cleared on commit/rollback, but arbitrary custom GUC values are not signed. Database policy trust cannot be assessed without the external RLS DDL.
4. **Medium — User ↔ Lessons runtime cycle.** Both services require one another for selected operations; this is a deployment/failure-coupling risk.
5. **Medium — local throttling.** User and Lessons in-memory limiters do not provide global per-identity limits across multiple replicas.
6. **Verification — no CI execution proof yet.** The new tests and builds must be executed on a working Go 1.27 runner and the optional database integration tests on a disposable provisioned database.

## Status

- Service/package boundaries: reviewed at module manifest, command and HTTP-client boundary level; direct service-to-service `go.mod` requirements were not found. Runtime dependency cycle and cross-owned staff tables are documented.
- Per-peer internal authentication and route authorization: implemented with regression tests.
- Gateway public/internal isolation: implemented with regression test.
- PostgreSQL runtime identity separation checks: implemented; DB role provisioning and grants remain external.
- Transaction-local context reuse tests: added, execution pending.
- Database ownership/RLS/policy certification: **not completed; release-blocking risks remain**.
- Overall security certification: **not granted**.
