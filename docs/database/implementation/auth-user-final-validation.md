# TASK 4 — Auth/User PostgreSQL Final Integration Hardening

**Date:** 2026-12-29  
**Repository:** `Quantum103/Tele_arch`  
**Working branches:** `implementation/postgresql-auth`, `implementation/postgresql-user`  
**Combined validation branch:** `validation/postgresql-auth-user`  
**Foundation baseline:** `integration/postgresql-foundation` at `ed31df183dd797205951989cb48af4c1bfe7b19d`

## Scope

This stage continues the Auth/User PostgreSQL integration work from TASK 3. It does not repeat the separate historical `audit/task-4-public-api` task (that public API audit is already present in `main`). The current scope is to close consistency/security gaps in the Auth-to-User staff authorization command flow and leave the combined implementation on the temporary validation branch. No merge into `main` or `integration/postgresql-foundation` is performed here.

## Findings corrected

### 1. Bind role-mutation actor IDs to the validated request identity

The service previously rejected an actor revision mismatch only when the actor ID inside the RLS context already equalled the method argument. If the IDs differed, the comparison was skipped.

- Added an explicit actor-context-presence check so absent and malformed actor contexts are distinguishable.
- Role grant/revoke methods reject a missing, malformed, or mismatched Auth-validated actor context.
- Both the durable grant/revoke entry points and the legacy service methods enforce this binding.
- The current Auth authorization snapshot revision must still equal the middleware-installed actor revision before mutation.

This is defense in depth in User Service; Auth independently rechecks the asserted actor's active administrator assignment under database row locks.

### 2. Separate command result revision from the current target snapshot

A replay bug existed when an old idempotency key was retried after another command had already changed the target again. Auth returned the current snapshot, but the original command's resulting revision was not separately represented. User could therefore confuse a later state change with the result of the replayed command.

The versioned Auth mutation response now contains:

- `command_resulting_revision`: immutable result recorded for the idempotency key; equal to the expected revision for a no-op, or expected + 1 when the role assignment changed.
- `authorization_revision`: revision of the current target snapshot returned with the response.

User validates the command-result revision independently, projects the latest snapshot, and records the immutable command result in its durable ledger. It no longer infers whether a historical grant/revoke succeeded by checking whether the role is still present in a newer snapshot.

### 3. Harden durable command completion

- Completing the same key with the same result is idempotent.
- Completing the same key with a different result is a conflict.
- Completing a nonexistent key returns not found.
- The result revision must be the expected revision or exactly one increment beyond it.
- The same bound is enforced by the User PostgreSQL table constraint.

### 4. Preserve signed service RLS boundaries

The service-only projection/command-ledger writes continue to use a signed User service context through the private repository helper. The regular actor/student helpers do not silently elevate. The User runtime role remains the database execution identity; no BYPASSRLS path was added.

## Regression coverage added or expanded

### User Service

- Auth snapshot validation, including a required command-result revision on mutation responses.
- Late replay after a subsequent role change: User completes the original command revision while refreshing the current projection to the newer revision.
- Ambiguous grant and revoke replay after simulated lost Auth responses.
- Missing, malformed and mismatched actor-context rejection.
- Durable PostgreSQL command-ledger reservation, stable original target revision, payload conflict, same-result completion, conflicting completion, missing-key completion, and no-op completion.
- Redirect rejection to ensure the internal Auth token is not forwarded to a different host.

### Auth Service

- Command-result revision is included in the versioned mutation response.
- PostgreSQL integration coverage for replaying an old grant after a later revoke, preserving the original command revision while returning the current snapshot.
- No-op grant and no-op revoke preserve the expected revision.
- Existing concurrent mutation, last-administrator and audit/outbox rollback scenarios remain in the integration test suite.

## Validation status and limitations

The source changes and test cases were committed. The following checks were **not executed successfully** in this environment:

- Go unit tests, vet and build;
- migrations on a live PostgreSQL 18 instance;
- Auth/User cross-service E2E flow;
- deployed Gateway/browser E2E.

The available container has Go 1.23.2 while the repository modules require Go 1.27.x (User pins 1.27.5); Docker is not installed. Recent GitHub Actions attempts on this repository completed before runner assignment: jobs reported `runner_id = 0`, empty runner name and no steps; the log endpoint returned `BlobNotFound`. These outcomes are not treated as source test failures or as successful validation.

## Remaining known limitations

- The initial `CreateStaffAccount` provisioning saga still uses its existing legacy role-grant path rather than the new User-side durable role-command ledger. The public staff-account creation operation itself is not made restart-idempotent by this stage.
- Auth's internal service token authenticates User Service as the caller; it does not independently prove the end-user session/MFA represented by `actor_staff_id`. The current trust assumption and mitigation boundary are documented in `docs/database/ownership/auth-user-authorization-trust-boundary.md`.
- Production readiness is not established until PostgreSQL 18 migrations, Go checks and cross-service E2E tests run on a working runner or equivalent local environment.

## Git disposition

- Auth implementation remains on `implementation/postgresql-auth`.
- User implementation remains on `implementation/postgresql-user`.
- Combined changes are copied to `validation/postgresql-auth-user` for review.
- `main` and `integration/postgresql-foundation` are not modified.
- No PR merge is performed by this task.

**Status:** implementation hardening completed statically; executable PostgreSQL/CI validation remains blocked.
