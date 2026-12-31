# PostgreSQL shared security foundation

**Status:** C2 implementation branch; PostgreSQL execution and Docker validation are pending.  
**Architecture contract:** [PostgreSQL ownership model and service contracts](./architecture/ownership-and-service-contracts.md)  
**Base:** `integration/postgresql-foundation` at `f58ecf7cdd3f846212ef0b827b6fb56e6a8ee4f7`

> **Historical snapshot:** this document describes the earlier C2 implementation state, not the current `main` branch. Since then, Auth/User/Lessons domain migrations and RLS policies have been added, and the legacy `user_system` / `lessons_system` credentials and login roles have been retired. For the current bootstrap and migration chain, use [PostgreSQL bootstrap](./postgresql-bootstrap.md) and the checked-in files under `db/migrations/`. Do not use the historical role table or follow-up list below as the current operational contract.

## 1. Scope

C2 introduces shared database security primitives only. It does not create Auth, User, or Lessons domain tables, move existing data, create domain RLS policies, modify repositories, or change business/API behavior.

Implemented foundation components:

- schemas `auth`, `user`, `lessons`, and `platform`;
- NOLOGIN schema/object-owner and security-function roles;
- a PostgreSQL HMAC-SHA-256 verifier for signed transaction-bound RLS context;
- protected key storage and registered system-operation relation;
- narrowly scoped key provision/revoke functions;
- append-only central Platform audit ledger and idempotent append function;
- persistent secret provisioning and an isolated one-shot key-provisioner container;
- Go canonical RLS-context signer contract and disposable PostgreSQL integration tests.

The signer is not wired into Auth, User, or Lessons in C2. Current application RLS policies and service transaction wrappers still require a later service-integration stage.

## 2. Schema ownership

| Schema | Owner | C2 objects |
|---|---|---|
| `auth` | `auth_owner` (NOLOGIN) | No domain tables |
| `user` | `user_owner` (NOLOGIN) | No domain tables |
| `lessons` | `lessons_owner` (NOLOGIN) | No domain tables |
| `platform` | `platform_owner` plus dedicated NOLOGIN technical owners | Context verifier interface, operation registry, key relation, audit ledger and security functions |
| `public` | Existing migration infrastructure | `public.tele_arch_schema_migrations` |

Runtime roles are not schema owners and have no schema CREATE. `platform_context_verifier` owns the protected key and registered system-operation relations and verifier/key functions. `platform_audit_writer` owns the central audit ledger and its append function. Both are NOLOGIN.

`pgcrypto` is installed in `platform` only if the extension is available in the server image and has not already been installed in another schema. Migration preflight fails closed otherwise. PUBLIC EXECUTE on functions in `platform` is revoked; only the verifier receives EXECUTE on `platform.hmac(bytea,bytea,text)`.

## 3. Role and privilege model

| Role | LOGIN | SUPERUSER | BYPASSRLS | Purpose |
|---|---:|---:|---:|---|
| `auth_runtime` | Yes | No | No | Auth schema and explicitly granted context-verification functions |
| `user_runtime` | Yes | No | No | User schema and explicitly granted context-verification functions |
| `lessons_runtime` | Yes | No | No | Lessons schema and explicitly granted context-verification functions |
| `user_system` | Transitional Yes | No | **Yes (legacy)** | Existing User system pool; retained because current repositories still use it |
| `lessons_system` | Transitional Yes | No | **Yes (legacy)** | Existing Lessons system pool; retained because current repositories still use it |
| `tele_arch_migrator` | Yes | No | No | Dedicated migration identity; controlled membership in owner roles with `INHERIT FALSE, SET TRUE` |
| `auth_owner` | No | No | No | Auth schema/object owner |
| `user_owner` | No | No | No | User schema/object owner |
| `lessons_owner` | No | No | No | Lessons schema/object owner |
| `platform_owner` | No | No | No | Platform schema and invoker/trigger-function owner |
| `platform_context_verifier` | No | No | No | Protected key/operation relations and SECURITY DEFINER verifier/provision functions |
| `platform_audit_writer` | No | No | No | Append-only audit table and append function |
| `platform_key_provisioner` | Yes | No | No | EXECUTE only on named key provision/revoke functions |
| `platform_audit_ingestor` | Yes | No | No | EXECUTE only on named audit append function |

Normal runtime roles receive USAGE only on their own service schema plus the minimum Platform schema access needed to execute the verifier. They receive no access to other service schemas, owner roles, migrator credentials, protected key relations, or generic SQL dispatch functions. Runtime roles have no CREATE on any schema and no DDL privileges.

The migrator requires controlled membership to transfer object ownership to NOLOGIN owner roles. Membership is configured with `INHERIT FALSE` so its ordinary connection does not inherit owner table/function privileges. `SET TRUE` is retained only for PostgreSQL ownership-transfer checks. The Migration Engine still forbids `SET ROLE` in migration SQL. The migrator is never mounted into application containers.

### Transitional constraints

C0 currently uses `user_system` and `lessons_system` as LOGIN/BYPASSRLS pools. Current service repositories still depend on these identities. C2 does not convert them to NOLOGIN because doing so without the corresponding User/Lessons repository and worker changes would break existing functionality. They are transitional, not the target architecture. A follow-up service integration must inventory and replace these pools with actor/student signed contexts or narrowly scoped NOLOGIN-owned SECURITY DEFINER operations, then revoke their credentials and set them NOLOGIN.

C0 contains unqualified SQL and explicit `public.*` references. C2 does not modify service SQL. Bootstrap therefore pins a clearly transitional search path of `pg_catalog, public, own_schema` for current service logins. Runtime CREATE on `public` is revoked. This is not the final C1-D state: service cutover must fully qualify service-owned SQL and remove `public` from runtime search paths.

## 4. Signed RLS context

Unsigned settings such as `app.rls_student_id` and `app.rls_telegram_id` are not accepted as identity. The sole context carrier is transaction-local `app.rls_context`:

```
base64url(canonical_payload).base64url(HMAC-SHA-256)
```

The canonical payload is UTF-8 fields separated by `|`. Fields are validated to exclude the separator; empty optional values remain empty fields. The 19 fields and their fixed order are:

1. format version (`v1`);
2. key ID;
3. issuer service (`auth`, `user`, `lessons`, or `platform`);
4. authenticated caller identity;
5. audience;
6. target schema;
7. resource;
8. action;
9. context type (`student`, `actor`, `service`, `system_operation`);
10. subject ID (student ID or registered system-operation code);
11. actor staff ID;
12. authorization revision (required and positive for actor context);
13. request ID;
14. correlation ID;
15. PostgreSQL transaction ID;
16. backend PID;
17. nonce;
18. issued-at Unix timestamp;
19. expiry Unix timestamp.

The database verifier validates format/version, issuer/type rules, caller-to-database-role mapping, audience/schema/resource/action equality, transaction ID, backend PID, nonce, time bounds, key status, HMAC, and (for system-operation contexts) a matching row in `platform.security_context_system_operations`. Maximum lifetime is five minutes and issued-at clock skew is limited to 30 seconds. HMAC comparison is constant-time for equal-length signatures.

Student context must be issued by User and contain a subject ID. Actor context must be issued by Auth and contain an actor staff ID plus positive authorization revision. System-operation context must be issued by Platform and identify an explicitly registered operation whose caller, audience, schema, resource, action and validity match. The operation registry starts empty; an operation becomes usable only through an authorized migration insert. No generic `system=true` bypass exists.

The verifier binds tokens to `txid_current()` and `pg_backend_pid()`. The token cannot be transferred to another transaction or backend. Set it with `set_config('app.rls_context', token, true)` inside the same transaction. COMMIT and ROLLBACK clear the setting.

Database entry points:

- `platform.verify_rls_context(token,audience,schema,resource,action,context_type)`: SECURITY DEFINER, owned by `platform_context_verifier`, returns verified claims or raises DENY.
- `platform.current_rls_context(audience,schema,resource,action,context_type)`: SECURITY INVOKER helper that reads the transaction-local setting and delegates to the verifier.
- `platform.secure_bytea_equal(left,right)`: non-public constant-time comparison helper.

Missing, malformed, tampered, expired, wrong-key, wrong-issuer, wrong-audience, wrong-scope, wrong-transaction, wrong-backend and unregistered system-operation contexts fail closed. There is no unsigned-GUC fallback. C2 does not create policies on future domain tables; each service domain migration must enable/force RLS where applicable and use the verifier in both USING and WITH CHECK predicates.

### Go signer contract

`shared/pkg/rlscontext` provides canonical payload encoding and HMAC signing. Middleware/repositories must authenticate the user/service first, begin a database transaction, obtain transaction ID and backend PID from that same transaction, then sign exact claims and set `app.rls_context` transaction-locally. The package does not authenticate callers or authorize business actions. Only trusted signer code may read the signing key. The key is not mounted into ordinary service containers in C2.

## 5. Protected keys and rotation

`platform.security_context_keys` is owned by `platform_context_verifier`. It stores key ID, 32-byte HMAC key material, validity bounds, revocation timestamp and creation time. Runtime roles, provisioner, ingestor and migrator do not receive SELECT on the table. The verifier reads key material only inside SECURITY DEFINER code.

`platform.provision_security_context_key(key_id,key_material,previous_valid_until)` and `platform.revoke_security_context_key(key_id)` are SECURITY DEFINER functions. They require `session_user = 'platform_key_provisioner'`; only that technical login receives EXECUTE. Key IDs cannot be reused. Provisioning is idempotent for the same key ID/material. Rotation marks the previous active key valid until the supplied overlap timestamp, limited to 15 minutes, then inserts the new key. Revoked or expired keys are rejected immediately.

The one-shot `platform-key-provisioner` container reads key and DB credentials only from read-only secret-file mounts, connects only as `platform_key_provisioner`, and calls the provisioning function with bind parameters. It does not log keys, passwords or connection URLs. The optional `PLATFORM_CONTEXT_PREVIOUS_KEY_VALID_UNTIL` accepts an RFC3339 timestamp to retain the previous key during a bounded overlap; omission expires the previous key immediately.

The existing secret initializer creates/reuses persistent random secrets for Platform key-provisioner and audit-ingestor logins, HMAC key and key ID. Files are root-owned, readable only by the designated container group, and mounted read-only. Existing C0 database credential generation is preserved. Removing the named secret volumes (for example via `docker compose down -v`) destroys persisted credentials and must be treated as an intentional database/secret reset.

## 6. Platform audit objects

`platform.audit_events` is the central append-only ledger. Its primary key is `(source_service,event_id)`; it stores schema version, actor type/ID, request/correlation IDs, action, entity reference, bounded JSON details and recorded time. UPDATE, DELETE and TRUNCATE are rejected. The table is owned by `platform_audit_writer`.

`platform.append_audit_event(...)` is SECURITY DEFINER and accepts calls only when `session_user = 'platform_audit_ingestor'`. It validates bounded event metadata and uses `ON CONFLICT (source_service,event_id) DO NOTHING` for idempotent at-least-once ingestion. The audit-ingestor login has no direct table SELECT/INSERT/UPDATE/DELETE grants; it only receives EXECUTE on the function.

C2 does not implement service audit outboxes, relays, Platform HTTP ingestion API, or audit read API. Those are follow-up application/worker tasks. Auth/User/Lessons must not receive direct DML on the central ledger.

## 7. Migration and deployment

C2 reserves global migration version `000001` in `docs/database/migration-version-registry.md`:

`db/migrations/000001_platform_security_foundation.up.sql`

The existing Runner remains unchanged: one root, one six-digit global stream, one advisory lock, checksum validation, one transaction per migration and no destructive down migration. The migration does not use `CREATE INDEX CONCURRENTLY`. It verifies role flags, controlled NOLOGIN memberships, database identity and pgcrypto availability.

For a new database/secret volume:

1. `docker compose up -d postgres` runs the existing secret initializer before PostgreSQL initialization.
2. Build the migration image from the repository root: `docker build -f deploy/docker/db-migrate.Dockerfile -t tele-arch-db-migrate .`.
3. Run the existing migration CLI as `tele_arch_migrator` using the migrator secret volume and database network. The PostgreSQL bootstrap guide contains the exact `docker run` pattern.
4. Apply migrations with `tele-arch-db-migrate up`.
5. Build and run the key provisioner after the migration: `docker compose --profile security-provisioning build platform-key-provisioner`, then `docker compose --profile security-provisioning run --rm platform-key-provisioner`.
6. Verify role flags, schema owners and grants using diagnostics below.

For an already initialized persistent PostgreSQL volume, PostgreSQL `docker-entrypoint-initdb.d` scripts do not run again. After the secret initializer has created Platform secret files, an operator must execute `deploy/postgres/init/10-create-roles.sh` once against the existing database as the bootstrap administrator, apply migration 000001 and run the key provisioner. Do not remove the data volume to trigger initialization on an existing DB.

Diagnostics (do not select or print secret material):

```sql
SELECT rolname, rolcanlogin, rolsuper, rolbypassrls
FROM pg_catalog.pg_roles
WHERE rolname IN (
  'auth_runtime','user_runtime','lessons_runtime','user_system','lessons_system',
  'tele_arch_migrator','auth_owner','user_owner','lessons_owner','platform_owner',
  'platform_context_verifier','platform_audit_writer',
  'platform_key_provisioner','platform_audit_ingestor'
)
ORDER BY rolname;

SELECT n.nspname, r.rolname AS owner
FROM pg_catalog.pg_namespace AS n
JOIN pg_catalog.pg_roles AS r ON r.oid = n.nspowner
WHERE n.nspname IN ('auth','user','lessons','platform');

SELECT
  pg_catalog.has_table_privilege('user_runtime','platform.security_context_keys','SELECT')
    AS user_can_read_context_key,
  pg_catalog.has_table_privilege('tele_arch_migrator','platform.security_context_keys','SELECT')
    AS migrator_inherits_context_key_access,
  pg_catalog.has_table_privilege('platform_audit_ingestor','platform.audit_events','INSERT')
    AS ingestor_has_direct_insert;
```

Expected results: `false`, `false`, `false`. Migrator owner-role membership should permit SET but not inherited USAGE.

## 8. Test and verification status

Added tests cover:

- Go signer canonical golden vector, invalid claims/key lengths, actor authorization revision, nonce uniqueness and key-file permissions;
- migration execution in a disposable PostgreSQL instance;
- role flags and schema/table/function grants;
- key table isolation and provisioning-function isolation;
- runtime DDL/SET ROLE denial;
- valid HMAC, actor revision requirement, registered system-operation scope;
- missing/unsigned, tampered, expired, wrong issuer/caller/audience, unknown-key context denial;
- same-transaction and cross-backend replay;
- transaction-local context cleanup and parallel context isolation;
- audit idempotency, direct-table denial and append-only UPDATE/DELETE/TRUNCATE protection.

**Execution status in this environment:** PostgreSQL integration tests, Compose validation and bootstrap regression tests have not been run. Available Go is 1.23.2, while the repository requires Go 1.27.0; Docker and `psql` are not installed. No real PostgreSQL result is claimed. Tests must be run with the project's Go 1.27 toolchain and disposable PostgreSQL 18.7 environment.

## 9. Required follow-up

1. Integrate the Go signer in trusted Auth/User/Lessons middleware and repositories, obtaining txid/PID within the same transaction.
2. Add per-table USING/WITH CHECK RLS policies in each service's domain migrations.
3. Replace User/Lessons LOGIN/BYPASSRLS system pools with actor/student contexts or named narrowly scoped NOLOGIN-owned functions; then set legacy system roles NOLOGIN and revoke their password volumes.
4. Qualify service SQL with owner schemas, remove transitional public search paths and verify no direct cross-schema SQL remains.
5. Implement service audit outboxes, Platform audit relay/API and approved audit reader/API.
6. Operate and monitor key rotation using the provisioner secret volume and bounded overlap.
7. Run the full PostgreSQL 18.7 security suite, clean-bootstrap, persistent-volume upgrade, Compose validation and migration CLI checks before treating C2 as verified.

The shared DB foundation is not production-ready for service row isolation until signer integration, domain RLS policies and real PostgreSQL tests have been completed.
