# Tele_arch PostgreSQL Migration Engine

This module contains the infrastructure used to discover, validate, and apply
versioned PostgreSQL SQL migrations. It does not create the application's
business schema.

## Architecture

- catalog is the filesystem and SQL metadata layer. It parses migration
  filenames, validates SQL input, computes exact SHA-256 checksums, and
  validates applied-history consistency.
- postgres owns a dedicated pgx connection, validates PostgreSQL identity,
  manages the schema-history table and advisory lock, and applies each
  migration atomically.
- cmd/migrate is the production CLI. It composes Catalog and Runner and owns
  environment-variable, signal, and exit-code handling.
- db/migrations contains the ordered, up-only SQL migration stream, including
  Platform security foundations, Auth, User, and Lessons domain migrations.

The dependency direction is one-way: CLI -> Catalog and PostgreSQL Runner;
PostgreSQL Runner -> Catalog and pgx. Application services and SQL repositories
must not import this migration module.

## SQL migration format

Files use this up-only format:

~~~text
NNNNNN_lowercase_snake_case_name.up.sql
~~~

The version is exactly six ASCII digits and must be positive. Versions are
unique and applied in ascending numeric order. Names begin with a lowercase
letter and use lowercase ASCII letters, digits, and single underscores.

Catalog loading reads direct regular files only. It rejects malformed names,
duplicate versions, invalid UTF-8, NUL bytes, empty/comment-only SQL, and
known statements that cannot run safely inside the engine's transaction
boundary. SQL syntax and permission errors that require PostgreSQL's parser
are reported during execution.

The checksum is SHA-256 over the exact SQL bytes. Do not normalize whitespace,
line endings, or encoding. Once a migration has been applied, do not edit,
rename, or remove it. Add a new higher-version migration to change the schema.
The engine deliberately has no destructive down/rollback command.

Each migration runs in its own explicit transaction. Multi-statement SQL uses
pgx simple protocol inside that transaction. Migration SQL and its history row
commit together or roll back together.

## PostgreSQL security and history

The runner accepts only a direct session authenticated as
tele_arch_migrator against database tele_arch. It rejects superusers and roles
with BYPASSRLS. Config cannot override the expected database or role. The
connection is a dedicated pgx.Conn, never a pool checkout or a runtime
service connection.

Inside each migration transaction, SET LOCAL ROLE is permitted only for the
approved no-login owner roles (auth_owner, user_owner, lessons_owner,
platform_owner, platform_context_verifier, platform_audit_writer). This lets
the migration apply DDL as the actual schema/object owner without changing
session_user; PostgreSQL automatically restores the migrator role at commit.
RESET ROLE is transaction-safe and permitted. After each migration body, the
runner issues RESET ROLE itself before inserting the history row, so the
migration history write always executes as tele_arch_migrator even when a
migration did not explicitly reset its local role. Session-level role changes
and session-authorization changes are rejected.

The PostgreSQL Compose bootstrap creates `tele_arch_migrator` as a dedicated
LOGIN role with `NOSUPERUSER NOBYPASSRLS`. It receives `CONNECT` and the
controlled database/schema privileges needed by the migration history table.
It is granted membership in the approved NOLOGIN owner/verifier roles with
`INHERIT FALSE` and `SET TRUE`; ordinary sessions do not inherit their data
privileges. The Runner permits `SET LOCAL ROLE` only for this fixed allowlist,
then resets the role before writing migration history. Migrations explicitly
transfer schema/object ownership to the intended NOLOGIN owner roles and grant
only service-specific runtime privileges. `CREATE` on `public` is revoked from
`PUBLIC`; runtime roles receive no database/schema DDL privileges and never
receive migration credentials. See `deploy/postgres/init/10-create-roles.sh`
and `docs/database/postgresql-bootstrap.md` for the live bootstrap contract.

History is stored in public.tele_arch_schema_migrations:

| Column | Type | Meaning |
| --- | --- | --- |
| version | BIGINT PRIMARY KEY | Positive, unique migration version |
| name | TEXT NOT NULL | Filename name |
| checksum | CHAR(64) NOT NULL | Lowercase SHA-256 |
| applied_at | TIMESTAMPTZ NOT NULL | Database-generated timestamp |
| execution_duration_ns | BIGINT NOT NULL | Execution time in nanoseconds |

The table is created only by migrate up, after acquiring the session-level
advisory lock. Existing table owner, columns, types, defaults, constraints,
RLS state, triggers, and rewrite rules are verified. The runner never silently
repairs or adopts an incompatible table. History is append-only from the
runner's perspective; already-applied records are never updated or deleted.

The runner uses pg_try_advisory_lock and pg_advisory_unlock on its dedicated
PostgreSQL session, with the project lock key DefaultAdvisoryLockKey. The lock
spans history validation and the entire migration sequence. Waiting is
cancellation-aware. Cleanup uses an independent bounded context; if unlock
cannot be confirmed, the dedicated connection is closed so PostgreSQL releases
the session lock.

If a migration fails, its transaction is rolled back and the CLI exits
non-zero. Successfully committed earlier migrations remain applied. Correct
the cause and add or repair only an unapplied migration; never rewrite a
migration already recorded in history.

## CLI

Run from the repository root:

~~~sh
go run ./db/migrate/cmd/migrate up
go run ./db/migrate/cmd/migrate status
go run ./db/migrate/cmd/migrate version
~~~

The default directory is db/migrations. Override it for local development
or tests:

~~~sh
go run ./db/migrate/cmd/migrate --migrations-dir ./path/to/sql status
~~~

Exactly one credential source is required:

- TELE_ARCH_MIGRATOR_DATABASE_URL: PostgreSQL URL provided directly.
- TELE_ARCH_MIGRATOR_DATABASE_URL_FILE: path to a file containing the URL.

If both are set, neither is set, or the selected value is empty, the CLI exits
with an error. It does not read DATABASE_URL or other runtime-service
variables. The URL must use the postgres or postgresql scheme, identify user
tele_arch_migrator, and select database tele_arch. The effective PostgreSQL
session identity is checked again by the runner. URLs and passwords are never
printed.

up loads Catalog and applies pending migrations. status displays every
migration with its applied state, database timestamp, and duration; it does
not create history. version prints the maximum applied version, or a clear
message when history is empty or absent. SIGINT and SIGTERM cancel the active
operation; runner cleanup closes the dedicated connection.

## Docker image

Build from the repository root:

~~~sh
docker build -f deploy/docker/db-migrate.Dockerfile -t tele-arch-db-migrate .
~~~

The multi-stage build uses Go 1.27 with CGO_ENABLED=0, trimpath, and stripped
production linker flags. The distroless static runtime contains only the
executable, CA certificates from the runtime base, and /migrations. It runs
as UID/GID 65532 and has no shell or Go toolchain.

Example secret-file launch:

~~~sh
docker run --rm --read-only \
  -e TELE_ARCH_MIGRATOR_DATABASE_URL_FILE=/run/secrets/migrator_database_url \
  -v /path/to/secret:/run/secrets/migrator_database_url:ro \
  tele-arch-db-migrate up
~~~

The image entrypoint selects /migrations, which is copied into the final
image at build time. The process does not need a writable filesystem or a
temporary directory. The image is intentionally not wired into
docker-compose.yml; deployment composition is a separate task.

## Testing and operational checks

From db/migrate:

~~~sh
go test ./...
go vet ./...
go build ./cmd/migrate
go mod tidy -diff
~~~

Catalog and CLI unit tests do not require PostgreSQL. Runner integration tests
use a temporary Docker PostgreSQL container when Docker is available, or an
explicitly configured disposable test database through
TELE_ARCH_MIGRATION_TEST_DATABASE_URL. The supplied test database must be an
isolated tele_arch database where the test administrator is a superuser and
where the migration test role and history table do not already exist.
Integration tests create and remove their own test migration role and history
objects. Do not point this variable at a production or shared database.

When neither Docker nor the test URL is available, PostgreSQL integration
tests are skipped with an explicit reason; skipped tests are not passing
integration tests. A running PostgreSQL server is required for real execution.
The CLI returns non-zero if connection, identity validation, catalog loading,
history validation, or migration execution fails.

## Business-schema boundary

This module supplies only the migration infrastructure. It does not mean the
application's business schema is complete. Actual migrations for Platform,
Auth, User, and Lessons are to be designed and delivered in separate tasks.
db/migrations currently contains no business migration.
