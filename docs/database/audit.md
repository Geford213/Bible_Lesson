# PostgreSQL audit and data map

**Audit baseline:** `e70fee4df040249ec2451ed8a3a54d4aaffd5a12`  
**Working branch:** `infrastructure/postgresql-database`  
**Scope:** static inspection of the current service configuration, PostgreSQL adapters, repository SQL, Compose wiring and existing architecture/audit documentation.

> This document records facts visible in the repository. It is not a DDL specification and does not claim that any table, constraint, grant or RLS policy currently exists in a live database. No PostgreSQL catalog was available to inspect.

## 1. Executive result

The repository has PostgreSQL client code in Auth, User and Lessons Services, but does not contain a self-provisioning database:

- There is no `db/` directory, SQL migration, schema dump, seed or migration executable in the inspected tree.
- `docker-compose.yml` has no PostgreSQL or migration service. PostgreSQL is an external deployment prerequisite.
- `.env.example` explicitly describes PostgreSQL as external and contains no bootstrap credentials or migration wiring.
- The repositories contain executable SQL that expects an existing `public`-schema data model.
- The Auth/User ownership boundary is incomplete: both services directly access staff account and role tables. The generic `audit_events` table is also accessed by Auth, User and Lessons.
- Lessons and User use transaction-local custom GUCs for student scope, but no database-side policy or signed-context verifier exists in the repository.

A clean deployment cannot become functional with the current Compose file alone.

## 2. Current connection topology

| Service | Configuration | Pools / expected identities | Startup and readiness behavior |
|---|---|---|---|
| Auth | `AUTH_DATABASE_URL` | One pool; repository validates `auth_runtime`, `NOSUPERUSER`, `NOBYPASSRLS` | Missing URL is tolerated during process construction, but DB readiness fails. Readiness also checks required tables and grants. |
| User | `DATABASE_HOST/PORT/NAME/USER/PASSWORD`, plus system credentials | Two independent pools: `user_runtime` and `user_system`; runtime must not bypass RLS, system is expected to have BYPASSRLS | Both pools are opened and pinged during startup. Missing or invalid DB configuration terminates startup. |
| Lessons | `LESSONS_DATABASE_URL`, `LESSONS_SYSTEM_DATABASE_URL` | Two independent pools: `lessons_runtime` and `lessons_system`; system expects BYPASSRLS | Both pools are opened and checked before the HTTP server starts. |
| Gateway / Frontend / bots / importDOCX | HTTP client configuration | No direct PostgreSQL pool in the current Compose/service topology | These components must continue to call the owning service over HTTP. |
| Redis | Internal Compose service | Used by Auth and importDOCX | Redis is already part of Compose; it is not a replacement for durable PostgreSQL records. |

### Configuration/documentation drift found

- Auth runtime code validates the role name `auth_runtime`, while `auth-service/README.md` still describes `bible_runtime`.
- User runtime code validates `user_runtime` and `user_system`, while `user-service/README.md` still documents the old `bible_runtime` naming and a single generic database user.
- User README says User Service never queries Auth-owned staff account data; current repository SQL nevertheless reads and mutates `staff_accounts`, `staff_roles` and `staff_role_assignments`. The higher-level README statement is therefore not true of this snapshot.
- Lessons README describes `audit_events` as a shared platform table, but Auth and User repository code also write/read the same unqualified table name. Its owner and service permissions have not been implemented.

These statements must be reconciled with implementation during the ownership-boundary work, not copied blindly into final docs.

## 3. SQL-backed table inventory

The names below are taken from SQL in non-test repository code. CTE aliases and query-local names are excluded. This list is a confirmed *table-reference inventory*, not proof that the tables exist in PostgreSQL.

### 3.1 Auth Service

| Table | Observed responsibility / fields used by repository SQL |
|---|---|
| `staff_accounts` | Staff identity/account state; `id`, `display_name`, `email`, `password_hash`, `account_status`, `must_change_password`, `auth_version`, MFA state/ciphertext/counter/timestamps, `updated_at`. User code also reads/updates Telegram and other staff-profile fields on this same row. |
| `staff_roles` | Role catalogue; `id`, `role_code`. |
| `staff_role_assignments` | Staff-to-role assignment; `id`, `staff_id`, `role_id`, `granted_by_staff_id`, `revoked_at`. |
| `staff_sessions` | Session digest and lifecycle; `staff_id`, `token_hash`, `csrf_token_hash`, `expires_at`, `last_seen_at`, `revoked_at`, user-agent/IP metadata, MFA verification timestamp. |
| `staff_mfa_challenges` | Challenge token digest, staff/auth version, challenge type, encrypted pending secret, expiry, consumption and attempt counters. |
| `staff_mfa_recovery_codes` | Staff-bound recovery-code digests and usage/deletion state. |
| `staff_mfa_device_rotations` | Pending encrypted device secret, expiry and rotation state. |
| `audit_events` | Auth audit records; actor, action, entity type/id, JSON details and timestamp. Auth also queries recent MFA reset events. |

Auth readiness explicitly requires the eight table names above in `public`: `staff_accounts`, `staff_roles`, `staff_role_assignments`, `staff_sessions`, `staff_mfa_challenges`, `staff_mfa_recovery_codes`, `staff_mfa_device_rotations`, `audit_events`.

### 3.2 User Service

| Table | Observed responsibility / fields used by repository SQL |
|---|---|
| `students` | Student identity/profile and status; `id`, `telegram_id`, `display_name`, `telegram_username`, `preferred_name`, `account_status`, registration/activity timestamps, `staff_label`, `course_mode_policy`. |
| `student_curator_assignments` | Student-to-curator assignment history; student ID, curator staff ID, status and assignment timestamp. |
| `staff_accounts` | Cross-service staff account/profile access; User queries status, display name, email and Telegram fields, and currently performs some account mutations. |
| `staff_roles` | Role catalogue read for staff authorization. |
| `staff_role_assignments` | Role membership and revocation; currently read and mutated by User as well as read by Auth. |
| `staff_referral_codes` | Staff referral codes, curator-only code, legacy code/HMAC and creation metadata. |
| `staff_lesson_referral_codes` | Staff referral codes bound to a lesson/course context. Exact columns and uniqueness rules must be frozen from the complete query path before DDL. |
| `staff_telegram_link_tokens` | Staff Telegram linking token digest, expiry and consumption. |
| `staff_notification_preferences` | Staff notification/reminder flags, timezone and quiet-hour settings. |
| `staff_event_notification_deliveries` | Durable staff event notification outbox/delivery state, attempt count, lease/error and retry timestamps. |
| `staff_audit_events` | HTTP/security audit trail with actor, action, outcome, method/path/status, source IP and user agent. This is distinct from the generic `audit_events` currently used elsewhere. |
| `conversations` | Student conversation, assigned curator, state and timestamps. |
| `conversation_participants` | Conversation participants and membership intervals. |
| `conversation_messages` | Conversation messages and sender/message metadata. |
| `conversation_message_reads` | Per-participant/message read state. |
| `conversation_message_deliveries` | Durable message-delivery outbox, channel, recipient, status, attempts, lease and retry scheduling. |
| `conversation_response_waits` | Response/reminder generation and scheduling state. |
| `student_chat_modes` | Per-student chat/conversation mode state. |
| `telegram_update_receipts` | Telegram update idempotency and lease; bot key, update ID, processing token, lease deadline and processed timestamp. |
| `audit_events` | Generic business audit writes for staff/assignment/student operations; overlaps with Auth and Lessons. |

### 3.3 Lessons Service

| Table | Observed responsibility / fields used by repository SQL |
|---|---|
| `course_categories` | Course category, title and sort order. |
| `courses` | Course metadata and publication state; category, slug, title, description, status, publisher and timestamps. |
| `course_lessons` | Course-to-lesson ordering via course ID, lesson ID and position. |
| `lessons` | Stable lesson identity referenced by course ordering and version records. |
| `lesson_versions` | Versioned lesson content; lesson ID, version number, title, description, status, creator and publication timestamp. |
| `lesson_questions` | Version-bound question number, prompt, expected answer, answer type, explanation and note. |
| `question_options` | Question options, key/text/order and correctness marker. |
| `question_criteria` | Criteria used by question review/evaluation. |
| `question_common_mistakes` | Common mistakes associated with a question. |
| `bible_passages` | Bible passage/book/chapter/verse range/translation/text/source metadata. |
| `question_bible_passages` | Question-to-passage relation. |
| `course_enrollments` | Student/course run, mode, curator, status and lifecycle timestamps. |
| `course_enrollment_lessons` | Immutable enrollment lesson/version/order snapshot. |
| `lesson_enrollments` | Student's lesson run, lesson/version, optional course enrollment, status and navigation/progress state. |
| `student_answers` | Saved answer by enrollment/version/question; answer text and timestamps. |
| `student_answer_options` | Selected options for a saved answer. |
| `answer_attempts` | Submission attempt, idempotency key, version/question, submitted text and processing status. |
| `answer_attempt_options` | Selected options captured for a submission attempt. |
| `answer_attempt_reviews` | Curator review decision/result for an attempt. |
| `bible_chapters` | Bible chapter content/cache. |
| `bible_chapter_telegraph_links` | Telegram publication links for Bible chapters. |
| `bible_chapter_telegraph_jobs` | Durable Telegram publication jobs, retries, lease and completion state. |
| `audit_events` | Course/lesson authoring, publication and review audit writes. Currently shares an unqualified table name with Auth and User. |

Lessons obtains student identity, account status, course-mode policy and curator assignment/access through User Service HTTP contracts. Its SQL stores student/staff identifiers for learning records but does not use User-owned tables as its identity source.

## 4. Confirmed ownership conflicts

| Table family | Current direct access | Target boundary to implement |
|---|---|---|
| `staff_accounts` | Auth and User | Auth owns credentials, MFA/security state and account lifecycle. User owns a distinct business staff profile. Link with a stable Auth staff ID; move User lifecycle changes behind internal Auth contracts. |
| `staff_roles`, `staff_role_assignments` | Auth reads; User reads and writes | User owns business roles and assignments. Auth obtains role/authorization data through a narrow authenticated internal contract (or a strictly read-only transitional interface with explicit removal plan). |
| `audit_events` | Auth, User and Lessons | Do not grant every service unrestricted read/write to a shared generic table. Choose explicit platform append-only ownership with narrow views, or split service-owned audit records. Auth's recent-MFA-reset query must remain supported. |
| `staff_audit_events` | User | User-owned request/security audit stream; keep conceptually distinct from the generic business audit event stream unless a deliberate unification is designed. |

A role boundary cannot be considered complete merely because connection strings use different usernames. Table grants and actual SQL operations must agree with the ownership model.

## 5. RLS findings

- User and Lessons repository adapters attach student identity to a Go context and write `app.rls_student_id` / `app.rls_telegram_id` with `set_config(..., true)` inside an explicit transaction.
- The transaction-local flag is intended to clear values after commit/rollback on a reused connection. Existing optional tests cover that cleanup when a test DB is configured, but the prior audit records that tests were not executed.
- A custom GUC is not an authenticated identity. A runtime role capable of issuing SQL can set its own custom GUC values. No HMAC verifier, protected secret/function, RLS policy DDL or FORCE RLS configuration is present in this repository.
- Runtime role identity checks exist; they verify current role name and SUPERUSER/BYPASSRLS flags. They do not prove actual table grants or policy expressions.
- System pools intentionally use BYPASSRLS for repository operations that have application-level authorization. They need schema/table-level grants limited to the exact operations in the current SQL inventory.

Signed database context and real PostgreSQL policy/grant tests are a separate blocking implementation phase.

## 6. Schema and compatibility decision for implementation

Current SQL is predominantly unqualified (for example `FROM staff_accounts`, `INSERT INTO audit_events`); some User queries explicitly name `public.*`; Auth readiness calls `to_regclass('public.…')`. Current pgx pool construction does not configure a custom schema search path.

**Safe first implementation baseline:** keep the existing table names resolvable in `public` while introducing explicit ownership through per-role table grants and migration ownership. Do not silently relocate tables into `auth`, `users` or `lessons` schemas in the first schema migration. Schema separation can be introduced later only with a reviewed `search_path` strategy or explicit qualification changes for every affected query, including the existing `public.*` references.

This preserves the current repository SQL contract while allowing the first database to be provisioned from scratch. It does not remove the need to resolve the shared staff/audit data boundary.

## 7. Missing evidence and next decisions

Before final DDL is authored, each table must have a column/type/constraint/index matrix derived from all read/write statements and domain structs. The following are not established by this static audit:

- Actual production data shape or existing external database contents.
- Existing column types/defaults, PK/FK/UNIQUE/CHECK constraints, indexes, triggers or policies.
- Whether external PostgreSQL has legacy tables or data that need non-destructive adoption.
- Exact retention and privacy-deletion behavior for all delivery/audit records.
- Final physical representation of staff identity/profile separation and audit ownership.
- Exact RLS policy predicates and service-specific table grants.

Do not generate destructive DDL or mark a role as least-privilege until those items are resolved and tested against a disposable real PostgreSQL instance.

## 8. Source files inspected

Primary implementation:
- `auth-service/internal/config/config.go`, `auth-service/cmd/main.go`, `auth-service/internal/repo/*.go`
- `user-service/internal/config/config.go`, `user-service/cmd/main.go`, `user-service/internal/database/postgres.go`, `user-service/internal/repo/*.go`
- `lessons/internal/config/config.go`, `lessons/cmd/main.go`, `lessons/internal/database/postgres.go`, `lessons/internal/repo/*.go`
- `docker-compose.yml`, `.env.example`, service READMEs and `deploy/README.md`

Existing audits:
- `docs/audits/task-5-architecture-security.md`
- `docs/audits/task-6-runtime.md`
- `docs/audits/task-7-final-integration.md`

The prior Task 7 report explicitly records that PostgreSQL provisioning, schema installation, roles/grants and RLS policies are absent and that the overall snapshot is not production-ready.
