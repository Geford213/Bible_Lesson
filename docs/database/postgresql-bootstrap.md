# PostgreSQL bootstrap and migration boundary

## Scope

The Compose stack now provisions one PostgreSQL database named `tele_arch`.
This is an infrastructure bootstrap, not the application's completed database
schema. No Auth, User, Lessons, or other domain tables are included. The
versioned migration directory currently contains only `.gitkeep`.

## Start and persistence

Start the database (the secret initializer is run first through
`depends_on: service_completed_successfully`):

```sh
docker compose up -d postgres
docker compose ps postgres
```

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
| `db_user_secrets` | User runtime/system passwords |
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
| `user_system` | NO | YES | User Service system/RLS-bypass operations |
| `lessons_runtime` | NO | NO | Lessons Service ordinary database access |
| `lessons_system` | NO | YES | Lessons Service system/RLS-bypass operations |
| `tele_arch_migrator` | NO | NO | Dedicated schema migration process |
| `platform_key_provisioner` | NO | NO | Narrowly scoped SECURITY DEFINER key provision/revoke functions only |
| `platform_audit_ingestor` | NO | NO | Idempotent Platform audit append function only |

No runtime or Platform technical LOGIN role is a superuser or has `BYPASSRLS`.
Only the two explicitly named transitional system roles have `BYPASSRLS`. The migration role remains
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
| User system | `DATABASE_SYSTEM_PASSWORD_FILE` | `/run/tele-arch-db-secrets/user/DATABASE_SYSTEM_PASSWORD` |
| Lessons runtime | `LESSONS_DATABASE_URL_FILE` | `/run/tele-arch-db-secrets/lessons/LESSONS_DATABASE_URL` |
| Lessons system | `LESSONS_SYSTEM_DATABASE_URL_FILE` | `/run/tele-arch-db-secrets/lessons/LESSONS_SYSTEM_DATABASE_URL` |
| Migration CLI | `TELE_ARCH_MIGRATOR_DATABASE_URL_FILE` | `/run/tele-arch-db-secrets/migrator/TELE_ARCH_MIGRATOR_DATABASE_URL` |
| Platform provisioner | `PLATFORM_KEY_PROVISIONER_DATABASE_URL_FILE` | `/run/tele-arch-db-secrets/platform/PLATFORM_KEY_PROVISIONER_DATABASE_URL` |
| User signed-context key | `PLATFORM_CONTEXT_HMAC_KEY_FILE` / `PLATFORM_CONTEXT_KEY_ID_FILE` | `/run/tele-arch-db-secrets/platform/PLATFORM_CONTEXT_HMAC_KEY` and `PLATFORM_CONTEXT_KEY_ID` |

The URLs consistently use database `tele_arch`, host `postgres`, port
`5432`, and their corresponding role. The Platform secret volume also contains
the audit-ingestor URL and the HMAC signing material; only the one-shot
provisioner and services that sign RLS contexts receive that volume. The User Service uses the same host,
port, and database with the distinct `user_runtime` and `user_system`
password files. The migration CLI reads only
`TELE_ARCH_MIGRATOR_DATABASE_URL` or
`TELE_ARCH_MIGRATOR_DATABASE_URL_FILE`; it never reads an application's
database variable.

## Migration CLI operation

The migration engine is intentionally not added as a mandatory Compose
dependency and does not run automatically during application startup. Build
its standalone image from the repository root:

```sh
docker build -f deploy/docker/db-migrate.Dockerfile -t tele-arch-db-migrate .
```

After `docker compose up -d postgres` reports the database healthy, a
one-off migration container can use the default Compose project network and
the migrator secret volume (the names below assume the project name
`tele-arch`; adjust them when overriding the Compose project name):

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

The first reviewed migration, `000001_platform_security_foundation`, creates
the owner schemas and shared signed-context/audit primitives. After applying
it, provision the persistent HMAC key once:

```sh
docker compose --profile security-provisioning build platform-key-provisioner
docker compose --profile security-provisioning run --rm platform-key-provisioner
```

The provisioner connects only as `platform_key_provisioner` and does not expose
the key in logs. The User service receives the same key through the read-only
Platform secret volume for signed context construction.

Running `up` against a directory with no pending domain migrations creates
only the migration history table (if it does not exist); it does not create
service domain tables. The image/CLI is not wired into Compose, and no application
service currently depends on migration completion. Once domain migrations
exist, a later deployment task can add a one-shot migration job and make only
the dependent applications wait for that job to complete successfully.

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
