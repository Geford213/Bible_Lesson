# PostgreSQL bootstrap and migration boundary

## Scope

The Compose stack provisions a PostgreSQL database named `tele_arch`, applies
the checked-in versioned migrations, and provisions the persistent Platform
and Auth signed-context keys before dependent services start. The current
migration set includes Platform security foundations, Auth domain tables, and
User domain tables. A Lessons-owned domain schema migration is not present in
this repository revision; the `lessons` PostgreSQL schema exists, but this
bootstrap must not be interpreted as proof that all Lessons application tables
have been provisioned.

## Start and persistence

Start the database and Redis for infrastructure-only diagnostics:

```sh
docker compose up -d postgres redis
docker compose ps postgres redis
```

For the full stack, plain `docker compose up -d` runs the following dependency
chain before database-backed application services are started:

1. `db-secret-init` creates/reuses persisted credentials and signing keys.
2. PostgreSQL initializes its bootstrap database and roles.
3. `postgres-role-hardening` idempotently reapplies the role/password bootstrap
   and restrictive grants using the persisted files.
4. `db-migrate` applies pending SQL migrations.
5. `platform-key-provisioner` inserts the persisted User and Auth signing keys.
6. Auth, User and Lessons may start after the one-shot jobs report success.

The PostgreSQL service uses the persistent `postgres_data` named volume and
has no published host port. It is reachable by the service name `postgres`
only on the private `database_net`. Its healthcheck uses TCP on
`127.0.0.1:5432`, so it does not mistake the temporary Unix-socket-only
PostgreSQL process used during first-time initialization for the final ready
server.

A normal `docker compose down` preserves the database and credential volumes.
Do not remove an individual credential volume while keeping `postgres_data`:
the stored PostgreSQL password verifier would then no longer match a newly
generated secret. `docker compose down -v` removes the database and all
credential volumes; use it only for an intentional full reset, because the
next start creates a new database with new credentials.

## Credential generation and storage

The one-shot `db-secret-init` service generates independent 32-byte
cryptographically random passwords (64 lowercase hexadecimal characters) for
the application, Platform technical and migration LOGIN roles and the internal
bootstrap superuser. It also generates a 32-byte Platform context HMAC key and
a separate 8-byte key ID. These values are persisted in the Platform secret
volume and are not printed by the initializer.
Credentials and derived connection URLs are stored in persistent named
volumes, not in `.env`, Docker build arguments, image layers, or application
logs. Existing valid credential files are reused on restart and are not
rotated automatically. Files are owned by root, group-readable only by GID
65532, and mounted read-only into the relevant consumers.

| Volume | Purpose |
| --- | --- |
| `postgres_data` | PostgreSQL data directory |
| `db_auth_secrets` | Auth runtime password and `AUTH_DATABASE_URL` |
| `db_user_secrets` | User runtime password |
| `db_lessons_secrets` | Lessons runtime/system URLs and passwords |
| `db_migrator_secrets` | Dedicated migration password and `TELE_ARCH_MIGRATOR_DATABASE_URL` |
| `db_postgres_secrets` | Internal `tele_arch_bootstrap` superuser password |
| `db_platform_secrets` | Platform provisioner/ingestor credentials, signed-context HMAC key and key ID |

The internal `tele_arch_bootstrap` role is created by the official PostgreSQL
image as its initialization superuser. Its credential is only for PostgreSQL
initialization/administration and must never be supplied to application
services or the migration CLI.

## Database roles

The bootstrap creates these LOGIN roles:

| Role | SUPERUSER | BYPASSRLS | Purpose |
| --- | --- | --- | --- |
| `auth_runtime` | NO | NO | Auth Service runtime |
| `user_runtime` | NO | NO | User Service ordinary database access |
| `user_system` | NO | NO | Retired User Service role retained as NOLOGIN/NOBYPASSRLS for compatibility |
| `lessons_runtime` | NO | NO | Lessons Service ordinary database access |
| `lessons_system` | NO | YES | Lessons Service system/RLS-bypass operations |
| `tele_arch_migrator` | NO | NO | Dedicated schema migration process |
| `platform_key_provisioner` | NO | NO | Narrowly scoped SECURITY DEFINER key provision/revoke functions only |
| `platform_audit_ingestor` | NO | NO | Idempotent Platform audit append function only |

No runtime or Platform technical LOGIN role is a superuser or has `BYPASSRLS`.
Only `lessons_system` has `BYPASSRLS`; `user_system` is NOLOGIN and NOBYPASSRLS. The migration role remains
`NOSUPERUSER NOBYPASSRLS`; it is not a runtime role and its credential volume
is not mounted into application containers.

The bootstrap revokes `CREATE` on schema `public` from `PUBLIC`, then grants
the migration role `CONNECT, CREATE` on database `tele_arch` and
`USAGE, CREATE` on schema `public`. These are the minimum privileges needed
by the current runner to create a migration-owned
`public.tele_arch_schema_migrations` history table and by future migrations
to create schemas. The bootstrap does not grant application roles database or
schema DDL privileges, table privileges, or object ownership. Later domain
migrations must explicitly create their schemas/objects and grant only the
required DML privileges to their owning runtime/system roles.

## Secret-file contracts

The Compose service environment and Go configuration use matching paths:

| Consumer | Environment variable | File in its read-only secret mount |
| --- | --- | --- |
| Auth | `AUTH_DATABASE_URL_FILE` | `/run/tele-arch-db-secrets/auth/AUTH_DATABASE_URL` |
| User runtime | `DATABASE_PASSWORD_FILE` | `/run/tele-arch-db-secrets/user/DATABASE_PASSWORD` |
| Lessons runtime | `LESSONS_DATABASE_URL_FILE` | `/run/tele-arch-db-secrets/lessons/LESSONS_DATABASE_URL` |
| Lessons system | `LESSONS_SYSTEM_DATABASE_URL_FILE` | `/run/tele-arch-db-secrets/lessons/LESSONS_SYSTEM_DATABASE_URL` |
| Migration CLI | `TELE_ARCH_MIGRATOR_DATABASE_URL_FILE` | `/run/tele-arch-db-secrets/migrator/TELE_ARCH_MIGRATOR_DATABASE_URL` |
| Platform provisioner | `PLATFORM_KEY_PROVISIONER_DATABASE_URL_FILE` | `/run/tele-arch-db-secrets/platform/PLATFORM_KEY_PROVISIONER_DATABASE_URL` |
| User signed-context key | `PLATFORM_CONTEXT_HMAC_KEY_FILE` / `PLATFORM_CONTEXT_KEY_ID_FILE` | `/run/tele-arch-db-secrets/platform/PLATFORM_CONTEXT_HMAC_KEY` and `PLATFORM_CONTEXT_KEY_ID` |

The URLs consistently use database `tele_arch`, host `postgres`, port
`5432`, and their corresponding role. The Platform secret volume also contains
the audit-ingestor URL and the HMAC signing material; only the one-shot
provisioner and services that sign RLS contexts receive that volume. The User Service uses the same host, port, and database with its single
`user_runtime` password file; it no longer has a system/BYPASSRLS connection
pool. The migration CLI reads only
`TELE_ARCH_MIGRATOR_DATABASE_URL` or
`TELE_ARCH_MIGRATOR_DATABASE_URL_FILE`; it never reads an application's
database variable.

## Migration CLI operation

The migration engine is packaged as the `db-migrate` Compose one-shot job and
runs automatically during a full stack startup. Build its standalone image
from the repository root to run it independently:

```sh
docker build -f deploy/docker/db-migrate.Dockerfile -t tele-arch-db-migrate .
```

After the migration job has completed, a one-off status container can use the
default Compose project network and the migrator secret volume (the names
below assume the project name `tele-arch`; adjust them when overriding the
Compose project name):

```sh
docker run --rm \
  --network tele-arch_database_net \
  --mount type=volume,source=tele-arch_db_migrator_secrets,target=/run/tele-arch-db-secrets/migrator,readonly \
  -e TELE_ARCH_MIGRATOR_DATABASE_URL_FILE=/run/tele-arch-db-secrets/migrator/TELE_ARCH_MIGRATOR_DATABASE_URL \
  tele-arch-db-migrate status

docker run --rm \
  --network tele-arch_database_net \
  --mount type=volume,source=tele-arch_db_migrator_secrets,target=/run/tele-arch-db-secrets/migrator,readonly \
  -e TELE_ARCH_MIGRATOR_DATABASE_URL_FILE=/run/tele-arch-db-secrets/migrator/TELE_ARCH_MIGRATOR_DATABASE_URL \
  tele-arch-db-migrate version
```

The first migration, `000001_platform_security_foundation`, creates the owner
schemas and shared signed-context/audit primitives. The key-provisioner job
runs after all pending migrations and before dependent application services.
It connects only as `platform_key_provisioner` and does not expose key
material in logs. The User service receives the same persisted key through a
read-only Platform secret mount for signed context construction.

The migration engine applies only SQL files actually present under
`db/migrations/`. In this repository revision, Auth and User migrations are
included, but a Lessons domain migration remains outstanding. Do not assume
that the presence of the Platform `lessons` schema means the Lessons domain
tables exist; add and validate the Lessons-owned migration before relying on
Lessons database operations in a fresh environment.

## Local checks

With the repository's Go 1.27 toolchain:

```sh
cd db/migrate
go test ./...
go vet ./...
go build ./cmd/migrate
go mod tidy -diff
```

Real PostgreSQL integration tests additionally require Docker or an explicitly
configured disposable `TELE_ARCH_MIGRATION_TEST_DATABASE_URL`. Compose
configuration validation requires Docker Compose. Do not point integration
tests at a production or shared database.
