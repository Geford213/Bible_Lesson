# Auth Service — database ownership and access audit

**Audit base:** `integration/postgresql-foundation`  
**Exact base HEAD:** `dcfe8ea99aa36eaaa46e97fda21734268d293ce1`  
**Audit branch:** `audit/database-auth-ownership`  
**Scope:** read-only code and contract audit. No schema, migration, API, configuration, adapter, or business-logic changes.

## 1. Auth Service data responsibility

### Facts confirmed by code

Auth Service implements staff password authentication, MFA enrollment and verification, staff session issuance/validation/revocation, password changes, MFA device/recovery-code lifecycle, administrative credential resets, and the staff identity projection used by other backend services.

The production composition in [`auth-service/cmd/main.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/cmd/main.go#L20-L105) wires one `StaffAuthRepository` to one `pgxpool.Pool`. The pool is configured with `MaxConns=10`, `MinConns=1`, and a five-second connect timeout. The same repository backs the staff authentication API and readiness check. There is no separate Auth “system” pool.

The repository implementation is one concrete `StaffAuthRepository` adapter, expressed across seven production Go files in `auth-service/internal/repo/`:

- [`persistence.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/persistence.go#L76-L162)
- [`staff_auth.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_auth.go#L20-L443)
- [`staff_admin.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_admin.go#L14-L322)
- [`staff_mfa.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_mfa.go#L13-L323)
- [`staff_mfa_device_rotation.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_mfa_device_rotation.go#L12-L348)
- [`staff_mfa_recovery_codes.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_mfa_recovery_codes.go#L10-L102)
- [`staff_mfa_self_management.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_mfa_self_management.go#L12-L187)

The Auth Service tree contains 53 tracked paths: 40 Go files, 10 `.gitkeep` placeholders, and the remaining module/documentation files. The audit covered the service entrypoint, configuration, domain/service/API layers, HTTP routes and middleware, the Redis-backed components, the complete production persistence adapter, its tests, Dockerfile, and Compose wiring.

### Architectural assessment

Auth is the clear owner of the *authentication secrets and security lifecycle*: password hashes, session secrets/digests, MFA challenges, encrypted TOTP material, recovery-code digests, and device-rotation state.

It is **not demonstrably the exclusive owner of the current physical `staff_accounts`, `staff_roles`, `staff_role_assignments`, or `audit_events` tables**. Other services read or mutate those same relations directly. The current physical schema therefore crosses service boundaries even where the business responsibility can be separated by columns or operations.

## 2. Full list of tables used by Auth

The eight table names below are the complete set of direct PostgreSQL relation names found in the Auth persistence adapter. `CheckReady` explicitly resolves each as `public.*`; ordinary repository SQL uses unqualified names.

| Table | Auth purpose | Direct Auth use |
|---|---|---|
| `public.staff_accounts` | Staff identity fields required to authenticate, authorize, maintain password/MFA state, and construct session identity | SELECT, INSERT, UPDATE |
| `public.staff_roles` | Resolve role identifiers and the administrator role; project role codes | SELECT |
| `public.staff_role_assignments` | Read current, non-revoked roles for login/session identity and administrative authorization | SELECT |
| `public.staff_sessions` | Persist, validate, touch, list, and revoke staff sessions | SELECT, INSERT, UPDATE |
| `public.staff_mfa_challenges` | Store and consume one-time password-authenticated MFA challenges | SELECT, INSERT, UPDATE, DELETE |
| `public.staff_mfa_recovery_codes` | Store one-time recovery-code hashes, count remaining codes, consume and replace them | SELECT, INSERT, DELETE |
| `public.staff_mfa_device_rotations` | Store pending encrypted TOTP-device rotations and track attempts, completion, cancellation, and expiry | SELECT, INSERT, UPDATE |
| `public.audit_events` | Record security/admin domain events and check the administrative MFA-reset cooldown | SELECT, INSERT |

There are no direct Auth SQL references to `public.staff_audit_events`. That is a separate User Service request-audit table, not a synonym for `audit_events`.


### Constraints and relations expected by the code (not verified DDL)

The current source implies the following relational shape. These are **application assumptions**, not evidence that the constraints/indexes currently exist:

- **`staff_accounts`:** stable `id` key; `email` is compared case-insensitively (`lower(email)=lower($1)`) and duplicate case-insensitive matches cause login to fail closed. Provisioning normalizes new emails to lowercase. The login query limits results to two rows as a duplicate detector. The code expects the account lifecycle values `active` and `inactive`, and integer `auth_version` to invalidate outstanding challenges/session expectations.
- **`staff_roles`:** `id` key and `role_code` text. Application behavior expects the codes `administrator` and `curator`; the administrator lookup expects a single logical role row. A unique constraint/index on `role_code` would enforce that assumption, but this report cannot confirm one.
- **`staff_role_assignments`:** `staff_id` references the account identity and `role_id` references the role catalogue; `revoked_at IS NULL` defines an active assignment. User Service also writes `granted_by_staff_id`. Its grant path uses `ON CONFLICT DO NOTHING`, and its revoke path expects to find one active assignment for a staff/role pair. The exact foreign keys and partial/unique index supporting those assumptions are unknown without migrations.
- **`staff_sessions`:** `staff_id` relates a session to an account; queries locate sessions by `token_hash` and require that digest to identify the session being authenticated/revoked. The row contains a separate `csrf_token_hash`, expiry/revocation/last-seen/MFA timestamps, user-agent and IP metadata. A uniqueness/index constraint for `token_hash` is a likely operational requirement but is not verified.
- **`staff_mfa_challenges`:** challenge digest, account ID, `auth_version`, type, expiry, attempt count, consumption state and optional pending encrypted secret are expected. Completion checks that the challenge version still matches the account version, so credential version changes invalidate old challenges. The digest must resolve to one challenge for the one-time consume flow.
- **`staff_mfa_recovery_codes`:** stores multiple `code_hash` values per account. Successful recovery deletes the matching hash; replacement deletes all prior rows for the account before inserting the replacement set. A per-code uniqueness/index constraint is likely required for efficient and unambiguous single-use consumption, but is not evidenced by current DDL.
- **`staff_mfa_device_rotations`:** a rotation has an account ID, status, encrypted pending secret, expiry, attempts, and completion time. Code expects to identify pending/unexpired rows, cap attempts, and null the pending ciphertext when completed/cancelled/expired. The `id` path value identifies one rotation.
- **`audit_events`:** expected columns include `actor_staff_id`, `action`, `entity_type`, `entity_id`, `details`, and `created_at`; `details` is consumed/produced as JSONB. Auth's cooldown query filters by actor, action, and creation timestamp.

The adapter relies on PostgreSQL to enforce row identity, referential integrity, uniqueness, and type/nullability rules; it does not recreate or comprehensively validate those constraints in application code. Since `db/migrations/` currently contains only its placeholder, none of the inferred constraints above can be asserted as installed.

## 3. CRUD matrix and code-level field expectations

### `public.staff_accounts` — SELECT / INSERT / UPDATE

- **SELECT:** `GetCredentialsByEmail` and `GetCredentialsByID` read `id`, `display_name`, `email`, `password_hash`, `account_status`, `must_change_password`, `mfa_enabled`, `auth_version`; related role codes are projected through the role tables. `GetActiveSessionByTokenHash` joins the account to a session and projects the current identity. MFA functions read `mfa_secret_ciphertext`, `mfa_last_counter`, `mfa_enabled_at`, and recovery-code rotation state.
- **INSERT:** `ProvisionStaffAccount` inserts `display_name`, `email`, `password_hash`, `account_status='inactive'`, `must_change_password=TRUE`, `auth_version=1`, and `updated_at`. The account is deliberately unusable until User Service activates it and grants its first role.
- **UPDATE:** password change/reset updates `password_hash`, `must_change_password`, `auth_version`, `mfa_challenge_last_issued_at`, and `updated_at`; account-status change updates `account_status` and `auth_version`; MFA operations update `mfa_enabled`, `mfa_secret_ciphertext`, `mfa_last_counter`, `mfa_enabled_at`, `mfa_recovery_codes_rotated_at`, and timestamps.
- **DELETE:** no Auth repository delete was found.

Code: [credential reads and password/session methods](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_auth.go#L29-L278), [account provision, password reset and status](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_admin.go#L14-L202), [administrative MFA reset](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_admin.go#L204-L322), [MFA state transitions](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_mfa.go#L119-L303), [device rotation](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_mfa_device_rotation.go#L12-L348), [recovery-code rotation](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_mfa_recovery_codes.go#L10-L102).

### `public.staff_roles` — SELECT

Auth reads `id` and `role_code`, including `role_code='administrator'` for administrative reset/status checks. The login/session projection reads the active role-code set via `staff_role_assignments` joined to this table. Auth has no INSERT, UPDATE, or DELETE against the role catalogue.

Code: [role projection](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_auth.go#L36-L46), [administrator role checks](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_admin.go#L37-L68).

### `public.staff_role_assignments` — SELECT

Auth reads `staff_id`, `role_id`, and `revoked_at`, joins to `staff_roles`, and considers only assignments where `revoked_at IS NULL`. This data is used both in the roles returned at login/session validation and to check whether an actor or target has the administrator role. Auth has no INSERT, UPDATE, or DELETE against role assignments.

Code: [active role projection](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_auth.go#L36-L46), [administrative password/status checks](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_admin.go#L37-L202), [admin MFA reset checks](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_admin.go#L204-L322).

### `public.staff_sessions` — SELECT / INSERT / UPDATE

- **INSERT:** `CreateSession` writes `staff_id`, `token_hash`, `csrf_token_hash`, `expires_at`, `user_agent`, and `ip_address`. The MFA completion path also writes `mfa_verified_at`.
- **SELECT:** session validation reads the owning staff ID, CSRF digest, expiry, last-seen timestamp, MFA verification timestamp, and current account/role projection. Session-listing reads session ID, user-agent/IP, creation/last-seen/expiry timestamps, and whether the session is current.
- **UPDATE:** `last_seen_at` is touched after successful validation; `revoked_at` is set on logout, password changes, account status changes, session revocation, MFA reset, and MFA credential rotations.
- **DELETE:** no Auth repository delete was found.

Code: [session insert/validation/listing/revocation](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_auth.go#L160-L443), [MFA-completion session insert](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_mfa.go#L303-L322).

### `public.staff_mfa_challenges` — SELECT / INSERT / UPDATE / DELETE

Auth stores a digest of a short-lived challenge token, `staff_id`, `auth_version`, challenge type, optional pending encrypted TOTP secret, expiry, attempt count, and consumption state. It creates challenges, reads the account associated with a challenge, atomically increments/consumes attempts, and deletes obsolete challenges following password reset/status deactivation/MFA reset.

Code: [challenge creation and consumption](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_mfa.go#L13-L118), [enrollment and login completion](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_mfa.go#L138-L303), [invalidation after credential/account changes](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_admin.go#L80-L190).

### `public.staff_mfa_recovery_codes` — SELECT / INSERT / DELETE

Auth reads the remaining-code count, inserts `staff_id` and `code_hash`, deletes a code hash when it is consumed, and replaces all existing hashes during recovery-code rotation/device replacement/admin MFA reset. Plain recovery codes are returned to the user once; the repository persists hashes.

Code: [MFA status projection](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_mfa_self_management.go#L12-L73), [one-time consumption and insert](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_mfa.go#L260-L303), [replacement helper](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_mfa_recovery_codes.go#L10-L102).

### `public.staff_mfa_device_rotations` — SELECT / INSERT / UPDATE

Auth creates a pending rotation containing `staff_id`, encrypted pending secret, and expiry; reads pending material while incrementing attempts; changes status to completed/cancelled/expired; nulls pending encrypted material and records `finished_at`. Pending rotations are cancelled during account security changes. No DELETE was found.

Code: [rotation lifecycle and expiry helpers](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_mfa_device_rotation.go#L12-L348).

### `public.audit_events` — SELECT / INSERT

Auth writes events with `actor_staff_id`, `action`, `entity_type`, `entity_id`, and JSON `details` for password changes/resets, account status changes, MFA enrollment/reset, device rotations, recovery-code rotation, and session revocation. Administrative MFA reset also SELECTs recent rows for the actor/action to enforce a 60-second cooldown.

Code: [password-change audit insert](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_auth.go#L113-L158), [session audit inserts](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_auth.go#L333-L443), [MFA event inserts](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_mfa.go#L185-L220), [administrative MFA cooldown and audit](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/staff_admin.go#L247-L322).

## 4. Data ownership and conflicts

The labels below describe observed usage and likely bounded-context responsibility; they do **not** make a final ownership decision. There are no domain DDL/migrations on the audited branch from which physical ownership, constraints, or grants can be proven.

| Table | Observed ownership/use | Assessment |
|---|---|---|
| `staff_accounts` | Auth creates inactive credential records and changes password/status/MFA fields. User Service reads the same row, assigns the first role, activates it, and updates Telegram ID/username. | **Shared physical table; ownership requires a decision.** Auth is the likely owner of credential/security fields; User has profile/Telegram and activation responsibilities. A single physical owner is not expressed in the current code. |
| `staff_roles` | Auth reads administrator/role codes. User Service resolves role IDs and uses role codes for staff-management, curator, notification, and conversation authorization. No application write to the role catalogue was found in the inspected repository files. | **Auth consumes another staff-management/authorization context.** The likely catalogue owner is the staff-management/authorization domain, but no current DDL or seed migration proves who creates or maintains it. |
| `staff_role_assignments` | Auth reads active assignments. User Service creates the first assignment during activation, grants roles, revokes roles, and uses assignments in many authorization queries. | **Auth consumes data maintained by User Service.** User Service is the probable operational owner of assignments; Auth is currently coupled to the table by direct SQL. |
| `staff_sessions` | Auth creates, validates, touches, lists, and revokes rows; no other direct use was found. | **Auth is the probable owner.** |
| `staff_mfa_challenges` | Auth creates, consumes, invalidates and deletes challenge records. | **Auth is the probable owner.** |
| `staff_mfa_recovery_codes` | Auth stores and consumes recovery-code hashes. | **Auth is the probable owner.** |
| `staff_mfa_device_rotations` | Auth owns pending TOTP-device replacement state and transitions. | **Auth is the probable owner.** |
| `audit_events` | Auth, User Service, and Lessons Service insert events; Auth also reads a subset and User Service has a student-specific privacy deletion. | **Jointly used; ownership and retention policy are unresolved.** It is not Auth-exclusive. |

### Direct cross-service table use found

User Service directly reads or writes `staff_accounts`, `staff_roles`, or `staff_role_assignments` in 21 repository files. Examples include:

- Account listing: [`staff_accounts.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/user-service/internal/repo/staff_accounts.go#L14-L29).
- Account activation: [`staff_account_activation.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/user-service/internal/repo/staff_account_activation.go#L13-L90).
- Role grant/revoke: [`staff_roles.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/user-service/internal/repo/staff_roles.go#L11-L33).
- Telegram binding/profile fields: [`staff_telegram.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/user-service/internal/repo/staff_telegram.go#L20-L181).
- Student/curator and referral authorization: [`staff_assignments.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/user-service/internal/repo/staff_assignments.go#L39-L153), [`staff_referral.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/user-service/internal/repo/staff_referral.go#L24-L198).
- Conversation and notification authorization also joins the same account/role tables; examples: [`conversation_delivery_authorization.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/user-service/internal/repo/conversation_delivery_authorization.go#L20-L150), [`staff_event_notifications.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/user-service/internal/repo/staff_event_notifications.go#L80-L110).

A further User Service repository, [`student_privacy.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/user-service/internal/repo/student_privacy.go#L40-L54), deletes `audit_events` where `entity_type='student'`. This does not show deletion of Auth's `staff_account` events, but it does show the shared event table has a service-specific privacy-deletion path and is not universally append-only.

Lessons Service does not directly query `staff_accounts`, `staff_roles`, `staff_role_assignments`, or Auth session/MFA tables in its repository adapters. It obtains staff identity/roles from Auth's internal session-validation response and authorizes staff handlers using that projection. Lessons does, however, INSERT into the same `audit_events` table from its authoring, review, publication, and question repository code; examples: [`course_authoring.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/lessons/internal/repo/course_authoring.go#L65-L90), [`curator_reviews.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/lessons/internal/repo/curator_reviews.go#L110-L207), [`lesson_authoring.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/lessons/internal/repo/lesson_authoring.go#L60-L80).

The separate `public.staff_audit_events` relation is read/written by User Service's request-audit adapter; Auth does not use it. See [`staff_audit_writer.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/user-service/internal/repo/staff_audit_writer.go#L1-L8) and [`staff_audit_events.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/user-service/internal/repo/staff_audit_events.go#L1-L18).

## 5. Inter-service dependencies

### Auth is a provider to three backend services

The internal staff-session route explicitly allows `user-service`, `lessons`, and `importdocx`. User Service and Lessons use the returned identity/role projection in their middleware and staff routes. importDOCX validates the staff session through Auth and forwards CSRF header/cookie where applicable.

The Auth module also has Mini App validation consumers (`user-service`, `lessons`) and a Mini App bulk-session revocation consumer (`user-service`). All are synchronous HTTP calls; there is no Auth gRPC implementation in the service.

### Internal endpoint inventory

| Endpoint | Allowed caller(s) | Data/operation returned or performed | Implementation |
|---|---|---|---|
| `POST /internal/v1/auth/session/validate` | User, Lessons, importDOCX | Validates staff session; returns ID, display name, email, roles, expiry, password-change and MFA flags; touches last-seen | [`handler.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/httpapi/handler.go#L70-L72), [`validateInternalSession`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/httpapi/handler.go#L820-L866) |
| `POST /internal/v1/auth/miniapp/session/validate` | User, Lessons | Checks Telegram-signed init data and matches Telegram identity to the Redis session; returns verified Telegram identity and expiry | [`miniapp_auth.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/httpapi/miniapp_auth.go#L39-L50), [handler](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/httpapi/miniapp_auth.go#L105-L151) |
| `POST /internal/v1/auth/miniapp/sessions/revoke-user` | User | Revokes all Mini App session keys for a Telegram account | [`miniapp_auth.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/httpapi/miniapp_auth.go#L74-L103) |
| `POST /internal/v1/auth/staff/accounts/provision` | User | Creates an inactive staff credential record and returns a one-time temporary password | [`staff_admin_internal.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/httpapi/staff_admin_internal.go#L44-L80), [service](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/service/staff_admin.go#L24-L59) |
| `POST /internal/v1/auth/staff/accounts/{staffID}/password/reset` | User | Rotates password and invalidates dependent challenges/sessions | [`staff_admin_internal.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/httpapi/staff_admin_internal.go#L82-L107) |
| `PATCH /internal/v1/auth/staff/accounts/{staffID}/status` | User | Changes Auth account status and invalidates sessions/challenges on deactivation | [`staff_admin_internal.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/httpapi/staff_admin_internal.go#L109-L133) |
| `POST /internal/v1/auth/staff/accounts/{staffID}/mfa/reset` | User | Reauthenticates administrator with current password and fresh TOTP, then resets target MFA state | [`staff_admin_internal.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/httpapi/staff_admin_internal.go#L135-L171), [service](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/service/staff_admin.go#L154-L170) |

The internal peer guard uses distinct per-caller tokens and explicit caller allowlists through [`RequireInternalServiceToken`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/shared/pkg/servicehttp/internal_auth.go#L27-L76). Auth config loads three separate variables: `AUTH_TOKEN_USER_SERVICE`, `AUTH_TOKEN_LESSONS`, and `AUTH_TOKEN_IMPORTDOCX` ([`config.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/config/config.go#L24-L58)).

### How other services consume the contracts

- User Service's [Auth client](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/user-service/internal/clients/auth/client.go#L1-L110) validates staff and Mini App sessions and invokes Mini App revocation. Its [lifecycle client](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/user-service/internal/clients/auth/staff_lifecycle.go#L1-L110) calls the provision/password/status/MFA routes.
- Lessons Service's [Auth client](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/lessons/internal/clients/clients.go#L1-L150) validates staff and Mini App sessions; staff handlers authorize from the returned `Roles` projection, for example [staff authoring](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/lessons/internal/handlers/staff_authoring.go#L1-L120).
- importDOCX's [Auth client](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/importDOCX/internal/client/auth.go#L34-L117) validates the staff session and may forward the browser's CSRF header/cookie.
- User Service's [staff lifecycle orchestration](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/user-service/internal/service/staff_management.go#L111-L168) coordinates provisioning and role activation. Its [middleware](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/user-service/internal/middleware/auth.go#L19-L40) consumes Auth's role projection for User API authorization.

### Existing lifecycle coordination

Staff creation is explicitly a two-service onboarding saga in User Service: Auth first creates an **inactive** credential record; User Service then opens its own database transaction, inserts the first role assignment, activates the account, and records the User-side event. If the second step fails, the inactive Auth row remains and the temporary password is not returned/logged. This avoids authenticating an unassigned account, but it is not one distributed transaction and no Auth outbox/compensation workflow was found in this path.

Code: [saga orchestration](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/user-service/internal/service/staff_management.go#L111-L138), [User activation transaction](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/user-service/internal/repo/staff_account_activation.go#L13-L90).

No Auth event publisher, message-broker consumer, or Auth-owned outbox writer was found in the audited service. Auth domain events are written synchronously into `audit_events`; HTTP request audit middleware additionally writes structured logs through `slog`, not a database row ([`handler.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/httpapi/handler.go#L119-L132)).

## 6. Current internal contracts and their limits

1. **Session identity contract:** the returned `Roles` are read from `staff_role_assignments` joined to `staff_roles` at session validation time. This makes Auth dependent on the live role tables, not merely on roles fixed at session issuance. The returned projection is non-secret, but it is also a cross-service authorization contract. Consumers must treat Auth as the source of session validity and must not infer that the account/role tables are Auth-exclusive.
2. **Mini App identity contract:** PostgreSQL does not store Mini App sessions. Auth verifies Telegram init data and persists replay/session state in Redis. User Service can request revocation after personal-data deletion.
3. **Staff lifecycle contract:** User Service requests Auth-owned password/MFA/account-security operations over HTTP, but it still directly manipulates the account row for first activation and role linkage, and directly reads the profile/role tables elsewhere.
4. **Role assignment contract:** there is no dedicated Auth role-management endpoint. User Service changes role assignments directly in PostgreSQL. Auth consumes that state with SELECTs. This is the most important missing ownership boundary.
5. **Audit contract:** all three data-writing services use `audit_events` directly. There is no central audit API or ownership contract for event taxonomy, retention, actor identity, or privacy deletion.

The code uses HTTP internal authentication, not gRPC. The shared per-peer guard binds the validated caller name to the request context. No Auth event/outbox integration was identified.

## 7. Security and PostgreSQL requirements

### Connection identity and configuration

- Auth supports `AUTH_DATABASE_URL` and `AUTH_DATABASE_URL_FILE`. If the `_FILE` path is non-empty it takes precedence, is read and trimmed, and an unreadable/empty file fails configuration; otherwise the direct environment value is used. See [`config.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/config/config.go#L24-L58).
- C0 Compose sets `AUTH_DATABASE_URL_FILE=/run/tele-arch-db-secrets/auth/AUTH_DATABASE_URL` and mounts the Auth secret volume read-only ([`docker-compose.yml`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/docker-compose.yml#L150-L190)). The bootstrap generates a URL for database `tele_arch`, host `postgres`, port `5432`, role `auth_runtime`, and `sslmode=disable` ([secret initializer](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/deploy/db-secrets/init-secrets.sh#L45-L56)).
- Auth opens only one PostgreSQL pool, with up to 10 connections. It uses no User-style “system” pool.
- The C0 bootstrap creates `auth_runtime` with `LOGIN NOSUPERUSER NOBYPASSRLS`; it creates `user_runtime` and `lessons_runtime` without RLS bypass, while only `user_system` and `lessons_system` are given `BYPASSRLS`. Auth does not connect as those system roles or as `tele_arch_migrator`. See [role bootstrap SQL](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/deploy/postgres/init/10-create-roles.sh#L19-L31).
- The migration role receives database/schema DDL grants in C0. These grants do not provision Auth runtime table access. C0 intentionally adds no domain tables or runtime table grants.

### Readiness and privilege contract

`StaffAuthRepository.CheckReady`:
1. pings PostgreSQL;
2. reads `current_user`, `rolbypassrls`, and `rolsuper`;
3. requires role name `auth_runtime`, `NOBYPASSRLS`, and `NOSUPERUSER`;
4. requires all eight relations to exist under `public`;
5. checks a fixed set of table privileges.

Code: [`persistence.go`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/repo/persistence.go#L76-L142).

A concrete mismatch exists between this check and the repository operations:
- `CheckReady` checks `SELECT` and `UPDATE` on `staff_accounts`, but `ProvisionStaffAccount` also executes `INSERT INTO staff_accounts`.
- `CheckReady` checks `INSERT` on `audit_events`, but administrative MFA reset executes `SELECT` from `audit_events` to enforce its cooldown.

Therefore readiness can report ready while those two operations still fail from missing table privileges. This is a code-level discrepancy; actual grants cannot be verified because the domain schema/grants do not yet exist.

### RLS, schema resolution, transactions

- The Auth runtime identity is explicitly checked as `NOBYPASSRLS`; Auth code does not attempt to bypass RLS.
- No Auth query was found that sets a custom GUC or establishes a transaction-local RLS context. If future policies require actor/tenant context, the current adapter contract does not supply it.
- Readiness resolves relations with explicit `public.*` names, but most repository SQL uses unqualified relation names. No explicit `search_path` is set in the Auth pool or transaction code. The current code therefore relies on PostgreSQL's effective search path resolving these names to the expected public relations.
- The role check probes `current_user`, but does not check `session_user` or `current_database()`. It verifies effective role name and role attributes, not the original login identity or the database name.
- Auth transaction boundaries keep credential/security state changes atomic: password update plus session revocation/challenge deletion/rotation cancellation/audit; administrative account status changes plus dependent revocation/audit; MFA enrollment/login; device rotation; recovery-code rotation; and administrative MFA reset. Read-only MFA status is also wrapped in a read-only transaction. Session creation/touch and some individual revocations use direct pool operations.
- Auth readiness requires both PostgreSQL and Redis. Mini App sessions, replay protection, and login/sensitive-action/Mini App rate limits are Redis-backed, not PostgreSQL-backed. Examples: [Mini App Redis session store](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/httpapi/miniapp_session.go#L54-L188), [Redis login limiter](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/httpapi/redis_login_limiter.go#L20-L30), [Redis Mini App rate limiter](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/auth-service/internal/httpapi/redis_miniapp_rate_limiter.go#L15-L70).

### Migration and container boundary

Auth does not create schema/tables or run migrations. The Auth image is a standalone Go service image; its Dockerfile builds/tests the Auth module and runs as the non-root distroless user ([`auth-service.Dockerfile`](https://github.com/Quantum103/Tele_arch/blob/integration/postgresql-foundation/deploy/docker/auth-service.Dockerfile#L1-L38)). Compose starts Auth only after PostgreSQL and Redis healthchecks pass; it does not depend on the migration CLI. That is consistent with C0's rule that infrastructure readiness is not proof of domain schema readiness.

## 8. Problems and inconsistencies in the current architecture

1. **Mixed table responsibility in `staff_accounts`.** Auth creates and mutates credential/security fields; User Service updates Telegram identity fields, activates accounts, and reads staff profile/role data. The physical row has at least two service-level responsibilities.
2. **Direct cross-service role-table access.** User Service is the writer of role assignments and uses role/account joins throughout staff, curator, student, conversation, and notification authorization. Auth reads the same tables for session role projection and admin authorization. A role-management API/contract is absent.
3. **Auth's role checks are coupled to User's database state.** Administrative password reset, account status changes, and MFA reset query `staff_roles` and `staff_role_assignments` directly. Auth cannot enforce these actions from its own credential store alone.
4. **Shared audit table has no single write contract.** Auth, User, and Lessons write `audit_events`; Auth reads one event subset; User has a student-data deletion path. Event taxonomy, retention, deletion semantics, actor identity and grants are not specified by a single owner.
5. **Readiness does not cover all runtime privileges.** Missing `staff_accounts INSERT` and `audit_events SELECT` checks can produce a false-ready result for specific operations.
6. **Connection identity checks are incomplete.** Auth does not verify `session_user` or `current_database()`; it also does not verify that `search_path` is the intended one.
7. **RLS requirements cannot be certified.** The runtime role is `NOBYPASSRLS`, but no Auth RLS context is established in code and no domain policies are present to validate. No claim is made that current RLS policies are correct or even installed.
8. **Current Auth README is stale relative to C0/code.** It instructs configuring role `bible_runtime` and describes a single `INTERNAL_SERVICE_TOKEN`; actual code checks `auth_runtime` and loads three per-peer `AUTH_TOKEN_*` environment variables. This audit records the discrepancy only; documentation changes are outside this task.
9. **Onboarding is a multi-service saga without a visible event/outbox.** Auth's inactive-row creation and User's activation/first-role transaction are separate. A failed second step leaves an inactive record by design; there is no shared transaction and no Auth outbox/compensation workflow visible in this code path.
10. **No live schema evidence exists on this branch.** `db/migrations/` contains only its placeholder. Physical columns, constraints, foreign keys, table owners, grants, RLS status/policies, and indexes remain unverified.

## 9. Recommendations for a future data-ownership model

These are recommendations for a later architecture decision, not changes made by this audit.

1. Define field-level ownership for the staff identity record. A likely direction is to keep password/MFA/session credentials with Auth and staff business/profile/Telegram data with the staff-management owner, joined by a stable staff ID. Decide whether this means separate schemas/tables or a clearly specified ownership API; do not let the physical table boundary make the decision accidentally.
2. Make one bounded context the authority for role catalogue and assignment writes. Replace direct cross-service assignment-table reads/writes with a documented role/authorization contract or a dedicated authorization context. Specify freshness, revocation latency, caching, and whether Auth session validation returns live roles or a versioned claim.
3. Give `audit_events` an explicit owner and contract, or split it into service-owned event tables with a deliberate central projection. Define event names, actor references, retention, privacy deletion, and which service may read or delete which event classes.
4. Specify the staff-onboarding saga: idempotency key, retry and reconciliation for provisioned inactive accounts, compensation policy, and a durable event if downstream services need to react. Preserve the current safety property that an unassigned account cannot authenticate.
5. Make the readiness privilege list mechanically match the SQL operations and add regression coverage for every required CRUD privilege. Include real PostgreSQL integration tests once domain migrations/grants are available.
6. In the next PostgreSQL/security task, decide whether to qualify all Auth queries with `public` or pin a safe explicit search path; verify both `session_user` and `current_user`, and verify `current_database()`.
7. Design and test RLS policies alongside the future domain schema. The Auth role must remain `NOBYPASSRLS`; define any required transaction-local identity context explicitly rather than relying on an undocumented GUC.
8. Keep `tele_arch_migrator` out of service processes. Application grants should be table/operation-specific and distinct from migration DDL privileges.

## 10. Open questions for a shared architecture decision

1. Is `staff_accounts` owned by Auth, User/staff management, or a separate Identity context? Which service may create, activate, deactivate, and change profile/Telegram fields?
2. Is `staff_roles` a platform IAM catalogue or a User/staff-management catalogue? Who seeds and versions role codes?
3. Should User Service continue to own role assignments, and what contract should Auth use for admin authorization? What is the required revocation freshness?
4. Should Auth's `staff_accounts.account_status` remain an Auth-owned authentication gate, or should the owning staff/profile context publish account lifecycle state to Auth?
5. Is `audit_events` a shared audit log with a central owner, or a set of service-owned event streams? Which data may be removed under student erasure and which security audit records must be retained?
6. Should the onboarding saga retry/reconcile inactive credentials automatically, expire them, or support a compensating Auth operation?
7. What exact grants, RLS policies, foreign keys, uniqueness constraints, indexes and ownership model will the first domain migrations establish? These cannot be inferred as existing facts from the current branch.

---

## Audit limits and validation

- This is a static repository audit of the verified branch HEAD. It did not connect to a PostgreSQL instance or inspect a live catalog.
- No unit/integration tests were run: only a new Markdown report is added; no executable code is changed.
- No SQL migrations, DDL, table grants, APIs, adapters, service configuration, Compose files, or business logic were modified.
- All ownership statements above are separated into code-confirmed usage and provisional architectural assessment. The report does not assign final ownership to shared relations.
