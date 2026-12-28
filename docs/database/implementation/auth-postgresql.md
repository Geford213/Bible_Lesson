# Auth Service PostgreSQL implementation

**Migration:** `000002_auth_domain_schema`  
**Schema:** `auth`  
**Runtime role:** `auth_runtime`  
**Object owner:** `auth_owner` (NOLOGIN)  
**Database:** `tele_arch`

This document describes the Auth-owned PostgreSQL implementation. The approved cross-service ownership contract and C2 Security Foundation remain authoritative.

## 1. Ownership boundary

Auth is the source of truth for staff credentials, authentication status, MFA state, active staff role assignments, role definitions, effective permissions, sessions and device rotations.

User remains the owner of staff business profiles, display names, Telegram identity/linking and staff business attributes. Auth no longer reads or writes those fields. The stable staff identifier is shared between service contracts; Auth's `staff_auth_accounts.id` is exposed internally as the generated, unique `staff_id` compatibility column.

Platform owns the central append-only audit ledger `platform.audit_events` and the migration history. Auth does not create, read or write either table directly. Auth emits local security events into `auth.security_events`; a trigger writes the matching record to `auth.audit_outbox` in the same transaction. The Platform audit relay/ingestion consumer is a separate follow-up integration and is not included in C3-A.

### Auth-owned relations

| Relation | Purpose |
|---|---|
| `auth.staff_auth_accounts` | Login email, password hash, authentication status/version, authorization revision and encrypted MFA state |
| `auth.staff_roles` | Role catalogue; seeds the existing `administrator` and `curator` codes |
| `auth.staff_permissions` | Permission catalogue |
| `auth.staff_role_permissions` | Role-to-permission relation |
| `auth.staff_role_assignments` | Active and historical staff role assignments |
| `auth.authorization_commands` | Idempotent role grant/revoke commands and optimistic authorization revision checks |
| `auth.staff_sessions` | Token/CSRF digests, expiry, activity and revocation state |
| `auth.staff_mfa_challenges` | Short-lived, one-time password-authenticated MFA challenges |
| `auth.staff_mfa_recovery_codes` | One-way SHA-256 digests of single-use recovery codes |
| `auth.staff_mfa_device_rotations` | Pending encrypted TOTP replacement material and rotation lifecycle |
| `auth.security_events` | Auth-local security audit and administrative cooldown history |
| `auth.audit_outbox` | Transactional events waiting for Platform audit ingestion |
| `auth.schema_version` | Readiness marker for Auth schema version 2 |

The first seven relations are the core data objects named by the ownership contract. The remaining relations support authorization, idempotency, local audit delivery and operational readiness. The former shared `audit_events` table is Platform-owned and is not recreated under Auth.

The existing application and User middleware use the role codes `administrator` and `curator`; the migration preserves/seeds those definitions. The permission catalog and role-permission mapping are created, but no permission codes are seeded because the approved C1-D documents and current source do not define a permission vocabulary or policy matrix. Auth returns the effective permission array (empty until an approved catalog is added); inventing grants from role names would silently change authorization policy.

## 2. Schema invariants and indexes

Migration `000002` defines primary/foreign keys, unique and partial-unique indexes, check constraints, timestamps and defaults.

Security-relevant invariants include:

- Login email is stored normalized and unique case-insensitively.
- Password hashes are non-empty encoded hashes; plaintext passwords are never persisted.
- Authentication status is constrained to `active` or `inactive`; credential and authorization revisions are positive.
- MFA-enabled accounts must have encrypted TOTP ciphertext and an enrollment timestamp. Disabled accounts must not retain an active TOTP secret.
- Session, challenge and recovery-code tokens are stored as 32-byte digests. Session and CSRF raw tokens are never stored.
- MFA recovery codes are persisted only as 32-byte one-way hashes.
- Challenge type, expiry, attempt count and one-time consumption state are constrained.
- TOTP rotation status controls whether pending encrypted material may remain. At most one pending rotation is allowed per staff account.
- Only one non-revoked assignment may exist for a staff/role pair. Historical rows are retained with `revoked_at`.
- Role grant/revoke commands have a UUID idempotency key and an expected authorization revision.
- Audit details are bounded JSONB values; the outbox source is fixed to `auth`.

Indexes are aligned with the adapter's lookup patterns: normalized login email; active staff/role assignment lookups; unique session/challenge digests; active session listing and expiry; recovery-code lookup; one-pending-device-rotation enforcement; actor/action/time security audit queries; pending outbox delivery.

## 3. Migration and legacy cutover

The Auth schema is created by:

```text
db/migrations/000002_auth_domain_schema.up.sql
```

Global version `000002` is reserved for Auth in `docs/database/migration-version-registry.md`. Platform owns `000001`. The project has one global six-digit migration sequence; there are no permanent per-service version ranges.

Apply it through the shared Migration Engine only:

```sh
cd db/migrate
TELE_ARCH_MIGRATOR_DATABASE_URL_FILE=/path/to/TELE_ARCH_MIGRATOR_DATABASE_URL \
  go run ./cmd/migrate --migrations-dir ../migrations up
go run ./cmd/migrate --migrations-dir ../migrations status
go run ./cmd/migrate version
```

The runner validates checksums and global version history, holds the session advisory lock, applies each migration and its history row in one transaction, and refuses modified applied migrations. There is no destructive down migration. Applications never run migrations and never receive the migrator credential.

### Legacy data handling

For an existing deployment, the migration copies the audited Auth credential fields from `public.staff_accounts`, role definitions from `public.staff_roles`, and assignments from `public.staff_role_assignments` when those source relations exist. It also preserves sessions, active MFA challenges, recovery-code digests, pending device rotations and the Auth MFA-reset cooldown event. It preserves IDs where the target has corresponding identifiers and advances identity sequences.

Because the dedicated migration role is not the owner of the legacy shared tables, an operator must grant it temporary `SELECT` on the legacy Auth source relations before applying migration `000002`: `staff_accounts`, `staff_roles`, `staff_role_assignments`, `staff_sessions`, `staff_mfa_challenges`, `staff_mfa_recovery_codes`, `staff_mfa_device_rotations`, and `audit_events`. This is a migration-only read grant; revoke it immediately after successful application. Do not grant these privileges to `auth_runtime`. The dedicated Auth CI workflow exercises the same temporary grant/revoke window on its disposable PostgreSQL fixture.

The migration preserves IDs, advances identity sequences, and seeds the current role codes only after the legacy role IDs are copied.

The migration fails closed when required legacy columns are missing, role codes collide case-insensitively, role/session/MFA records point to missing accounts/roles/grantors, multiple pending device rotations exist for one account, or duplicate active assignments would violate the new constraints. It does not drop, rename, alter or revoke privileges on the legacy tables. This is deliberate: User Service must complete its API cutover before a separate reviewed cleanup migration removes legacy relations.

Only `staff.mfa.reset` rows from legacy `public.audit_events` are copied into Auth-local cooldown history. Other services' audit records are not imported into Auth.

## 4. Runtime connection and privileges

Auth uses only `auth_runtime` for ordinary PostgreSQL operations. The application reads:

- `AUTH_DATABASE_URL`, or
- `AUTH_DATABASE_URL_FILE` (when set, the file path takes precedence and unreadable/empty files fail configuration).

Do not put credentials in source code or logs. Compose mounts the Auth URL as a read-only secret file at `/run/tele-arch-db-secrets/auth/AUTH_DATABASE_URL`.

The application pool is pinned to `search_path = pg_catalog, auth`, but all Auth table references remain explicitly schema-qualified. Readiness also rejects any lingering Auth runtime grants on the legacy `public.staff_*` relations or on Platform's central audit ledger; existing deployments must remove those grants through their reviewed legacy-owner migration, not give Auth runtime additional ownership powers. Readiness verifies:

- successful PostgreSQL ping;
- `current_user = session_user = auth_runtime`;
- database `tele_arch`, expected search path, `NOSUPERUSER` and `NOBYPASSRLS`;
- Auth schema version and required tables/function;
- the expected absence of RLS on Auth relations;
- required table/sequence privileges and the absence of CREATE, User/Lessons schema access, outbox/key-store access and migration-history access.

`auth_owner` owns the Auth schema objects and is NOLOGIN. `auth_runtime` receives only required DML/sequence privileges. It cannot create objects, modify grants, change ownership, execute migrations, read the outbox, inspect Platform HMAC keys or directly access User/Lessons relations. The application never uses `tele_arch_migrator`, `platform_key_provisioner` or `platform_audit_ingestor`.

## 5. RLS and the C2 signed-context contract

Auth-owned tables intentionally do not enable RLS in this migration. Auth must resolve credentials before a staff actor exists and must validate current roles and security state across staff accounts. Its database boundary is the dedicated `auth_runtime` role plus the private `auth` schema and least-privilege object grants. Enabling actor RLS mechanically would block pre-authentication and cross-account security operations without providing a meaningful row isolation boundary.

No unsigned GUC is used as identity. Auth does not set `app.rls_student_id`, `app.rls_telegram_id` or `app.rls_context` for this schema. The C2 `platform.verify_rls_context` and `platform.current_rls_context` functions remain available for other service schemas and future reviewed Auth operations that genuinely require scoped RLS. If a later Auth table needs row-level isolation, its migration must define a concrete resource/action policy and use the C2 signed, transaction/backend-bound context; it must not add an unsigned fallback.

## 6. Repository and transaction boundaries

All Auth repository SQL now targets `auth.*`. It does not directly query User-owned `staff_profiles`, legacy User/role tables, Lessons relations or Platform's central audit ledger.

The existing transaction boundaries remain in place for credential changes, account status changes, session revocation, MFA enrollment/login, recovery-code rotation, device rotation, administrative MFA reset and authorization changes. Security-event inserts and outbox trigger writes participate in the originating transaction. Role and account-status mutations share a transaction-scoped PostgreSQL advisory lock so reciprocal concurrent administrator demotions cannot both pass a stale active-admin count. Database unique/FK/check failures and serialization/deadlock errors are translated into Auth domain errors.

The authorization adapter additionally exposes current roles, permissions and an `authorization_revision`. Role grant/revoke requests require a caller-provided command UUID and expected revision; conflicting stale revisions fail instead of silently overwriting newer authorization state. Removing the last active administrator is rejected.

## 7. Internal service contracts and compatibility

The existing staff login/session endpoints remain. Internal session validation now includes current roles, permissions and authorization revision in addition to the prior identity/session fields.

Auth exposes User-Service-token-protected internal endpoints. The canonical staff authorization API is contract version 1:

| Method | Path | Purpose |
|---|---|---|
| GET | `/internal/v1/auth/staff/accounts/{staffID}/authorization` | Read current Auth-owned account status, role codes, permissions, login email and revision |
| POST | `/internal/v1/auth/staff/authorization/roles/grant` | Grant a role using the User Service command DTO |
| POST | `/internal/v1/auth/staff/authorization/roles/revoke` | Revoke a role using the same DTO |

The earlier `PUT/DELETE /internal/v1/auth/staff/accounts/{staffID}/roles/{roleCode}` routes remain temporarily available for existing internal callers. New User Service clients use only the POST contract.

Every request is authenticated with `X-Internal-Service-Token` for the `user-service` caller and carries `X-Contract-Version: 1`. Snapshot reads also carry `X-Request-ID` and `X-Correlation-ID`. Grant/revoke requests repeat those trace values in the JSON body and carry the matching `Idempotency-Key` header. The request body is:

```json
{
  "api_version": 1,
  "actor_staff_id": 100,
  "expected_authorization_revision": 4,
  "target_staff_id": 200,
  "role_code": "curator",
  "idempotency_key": "<64 hexadecimal characters>",
  "request_id": "<request identifier>",
  "correlation_id": "<correlation identifier>"
}
```

Snapshot and successful role-command responses use the User Service DTO: `api_version`, `staff_id`, `auth_status`, `role_codes`, `permissions`, `authorization_revision` and `login_email`. The snapshot is read from Auth-owned rows in one PostgreSQL statement, so account state, role assignments and revision share one MVCC statement snapshot. Unknown accounts return 404; malformed IDs, headers or commands return 400.

The 64-character hexadecimal idempotency key is deterministically mapped to a namespaced UUID stored in the existing `auth.authorization_commands` primary key. Replays with the same actor, target, role, operation and expected revision do not execute the mutation again; they return the latest authoritative snapshot. Reusing the key for a different command returns 409. Request and correlation IDs are stored on `auth.security_events`; the existing trigger copies them to the audit outbox in the same transaction. The role assignment change, authorization revision increment, security event/outbox trigger and completed idempotency result share one PostgreSQL transaction. The existing transaction-scoped advisory lock and target row lock serialize mutations; stale revisions return 409 and do not overwrite newer state.

Auth independently verifies that the asserted actor account is active and currently holds the `administrator` role; failure returns 403. The caller is the authenticated internal User Service. The existing contract does not forward the browser session token to Auth for a second actor-session-bound verification, so Auth relies on the private service-token boundary for actor-ID provenance. Self-role changes remain rejected by the existing domain rule; removal of the last active administrator remains prohibited. The current Auth domain has only `active` and `inactive` account states and permits role assignment to an inactive account; this API does not introduce a new target-status restriction.

Expected errors are 400 (invalid input or unsupported contract version), 401 (missing/invalid internal service token), 403 (actor is not an active administrator), 404 (unknown staff account or role), 409 (stale revision, last-administrator invariant or idempotency-key conflict), and 500/503 (unexpected Auth/database failure or unavailable Auth API). Auth Service logs internal failure details and does not include credentials, service tokens or idempotency secrets in responses. User Service must fail closed for non-2xx responses and malformed snapshots.

The additional legacy `GET /internal/v1/auth/staff/roles` catalogue endpoint remains token-protected.

The provisioning API shape remains compatible, but Auth no longer persists `display_name`: that field is User-owned. Auth returns the existing JSON field with an empty value until callers combine the Auth identity response with User's staff-profile contract.

For the new internal grant/revoke operations, `actor_staff_id` is an assertion supplied by the authenticated `user-service` caller after it validates the initiating staff session. Auth independently verifies that the referenced actor is currently active and has the `administrator` role, and serializes the mutation with other security-state changes. The current service contract does not forward the browser's session token to Auth for a second, actor-session-bound verification; this remains a trust assumption on the internal User Service boundary.

**Cutover limitation:** this C3-A branch implements the Auth-side contracts and retains legacy public relations without destructive changes. It does not yet update User Service consumers to stop using direct SQL against `public.staff_accounts`, `public.staff_roles` and `public.staff_role_assignments`. User-side API adoption, staff-profile composition and legacy table retirement must be a separate follow-up before the cross-service ownership cutover is complete.

## 8. Real PostgreSQL testing

Auth's repository integration tests use `AUTH_TEST_DATABASE_URL` and a real isolated PostgreSQL database whose C2 and Auth migrations have already been applied. Without this variable, the real database tests explicitly skip; a skip must not be reported as a successful integration test.

The audit-outbox fault-injection test additionally accepts `AUTH_TEST_DATABASE_ADMIN_URL`, used only to install and remove a temporary trigger that rejects outbox inserts. The Auth repository operation under test still uses `AUTH_TEST_DATABASE_URL` and `auth_runtime`; without the admin URL or its required trigger privileges, that one test explicitly skips.

The test suite covers schema readiness and identity, constraints/indexes, credential provisioning and duplicate email, authorization snapshots, role grant/revoke and idempotent/concurrent command replay, stale revision rejection, MFA enrollment, recovery-code login, session listing/revocation, device rotation start/cancel/complete, negative runtime privilege checks, and an optional legacy cutover fixture that verifies preserved account/session/challenge/recovery/rotation/cooldown data.

Example after the shared migration runner has applied migrations to a disposable database:

```sh
AUTH_TEST_DATABASE_URL='postgres://auth_runtime:<test-password>@127.0.0.1:5432/tele_arch?sslmode=disable' \
  go test -count=1 ./internal/repo
go test ./...
go vet ./...
go build ./...
```

The repository's PostgreSQL foundation workflow uses PostgreSQL 18.7 and Go 1.27. C2's latest recorded workflow attempts were failing when this Auth implementation was started; their logs were not available during the implementation. Do not treat C2's previous failed attempts as passing validation.

## 9. Operational limitations and follow-up

- The Platform audit relay that publishes `auth.audit_outbox` rows to `platform.append_audit_event` is not part of C3-A. Local event/outbox atomicity is implemented; central delivery is pending a Platform relay task.
- User Service role-management/activation consumers and staff-profile composition must adopt the new Auth internal contracts. This branch keeps legacy shared relations for a staged cutover.
- The C2 Security Foundation bootstrap/migration has a separate operational prerequisite: the migrator must have the documented owner-role memberships when owner roles are transferred. The existing base bootstrap documentation and script should be reconciled and validated on a clean persistent PostgreSQL volume before production rollout.
- Auth table RLS is intentionally not enabled; any future row policies require a separate resource-specific security review.
