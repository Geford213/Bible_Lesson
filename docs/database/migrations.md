# PostgreSQL database migrations

## Scope

This document describes the production migration infrastructure in
db/migrate/. It does not describe or declare a completed application
database schema. Platform, Auth, User, and Lessons business migrations are
separate deliverables and must be designed independently.

## Components and data flow

catalog/ discovers direct SQL files under db/migrations/, parses the
versioned filename, validates content and transaction compatibility, computes
the SHA-256 digest of the exact file bytes, and offers history validation and
status calculation.

postgres/ validates the active PostgreSQL session, owns one dedicated pgx
connection, manages public.tele_arch_schema_migrations, takes the session
advisory lock, and applies each pending migration in a transaction. It does
not use a connection pool.

cmd/migrate/ supplies the up, status, and version commands. It loads only the
migration-specific secret variables, handles SIGINT/SIGTERM, closes the
runner, and returns non-zero status on failure.

The execution flow for up is:

1. Validate database URL syntax and its declared migration user/database.
2. Connect through pgx and let Runner verify the effective PostgreSQL role,
   database, rolsuper, and rolbypassrls.
3. Discover and validate the SQL catalog.
4. Acquire the session-level advisory lock on the same connection used for all
   subsequent database work.
5. Verify the history table, read applied rows, call catalog.ValidateHistory,
   and calculate statuses through catalog.CalculateStatus.
6. Apply only pending migrations, each with its own transaction and history
   insert.
7. Release the advisory lock and close the dedicated connection.

## SQL file policy

The only supported file naming convention is:

~~~text
NNNNNN_lowercase_snake_case_name.up.sql
~~~

The version consists of six ASCII decimal digits and must be greater than zero.
A version may occur only once. The name starts with a lowercase ASCII letter
and contains lowercase ASCII letters, digits, and single underscores.

Checksums are SHA-256 hashes of the exact SQL bytes. Do not change file content,
line endings, filename, or version after application. A new schema change is
delivered as a new, higher-version migration. Missing, renamed, duplicate, or
checksum-modified applied migrations stop execution before pending SQL runs.

The engine accepts transaction-compatible migration SQL only. Transaction
control statements and operations such as database/tablespace creation or
deletion, VACUUM, ALTER SYSTEM, concurrent index maintenance, and concurrent
materialized-view refresh are rejected. SQL is executed using pgx simple
protocol inside an explicit per-migration transaction. The schema changes and
the corresponding history insert are atomic.

## PostgreSQL identity and privileges

Production migrations must connect directly as tele_arch_migrator to
tele_arch. The role must be NOSUPERUSER and NOBYPASSRLS. The runner checks
both current_user and session_user, as well as the current database and role
flags. A runtime service role, inherited/assumed role, superuser, or other
database is rejected.

The Compose PostgreSQL bootstrap creates `tele_arch_migrator` as `LOGIN
NOSUPERUSER NOBYPASSRLS`. It grants the role `CONNECT` and `CREATE` on database
`tele_arch`, plus `USAGE` and `CREATE` on schema `public`. This permits creation
of the migration history table and future schemas while keeping all runtime
roles free of DDL privileges. `CREATE` on `public` is revoked from `PUBLIC`.
The migration identity is never used by an application service.

## History table

The runner creates this table only in up, after it has acquired the
advisory lock:

| Column | PostgreSQL type | Constraint/behavior |
| --- | --- | --- |
| version | BIGINT | Positive primary key |
| name | TEXT | Not null |
| checksum | CHAR(64) | Not null, lowercase SHA-256 |
| applied_at | TIMESTAMPTZ | Not null, database-generated |
| execution_duration_ns | BIGINT | Not null, non-negative nanoseconds |

The table must be owned by tele_arch_migrator. The runner checks relation
kind, owner, exact column layout and types, timestamp default, primary key,
positive-version and nonnegative-duration constraints, checksum format
constraint, RLS state, triggers, and rewrite rules. It rejects an incompatible
table and never attempts to repair, transfer, drop, or recreate it.

status and version are read-only and do not create the history table.
When it is absent, every discovered migration is pending and there is no
current version. Applied records are append-only for the migration engine.

## Advisory locking and failure recovery

The runner uses the project-specific DefaultAdvisoryLockKey and PostgreSQL
session functions pg_try_advisory_lock and pg_advisory_unlock. Lock polling
defaults to 250 ms and observes context cancellation. The lock is acquired
before history inspection and remains held across all pending migrations on
the same dedicated connection.

Each migration begins a transaction, executes the complete multi-statement
SQL body, inserts the history row with database-generated applied_at and
measured nanosecond duration, then commits. An SQL or history-write failure
rolls back the current migration and returns version/filename context. Previous
committed migrations remain applied. The runner does not offer a destructive
rollback command.

Unlock cleanup uses a bounded background context. If unlock cannot be
confirmed, the dedicated session is closed so PostgreSQL releases its
session-level lock. Panic cleanup runs before panic propagation. SIGINT and
SIGTERM cancel active work and still allow connection cleanup.

## CLI reference

From the repository root:

~~~sh
go run ./db/migrate/cmd/migrate up
go run ./db/migrate/cmd/migrate status
go run ./db/migrate/cmd/migrate version
~~~

The default SQL directory is db/migrations. Use
--migrations-dir PATH to override it.

Exactly one database credential source must be set:

| Variable | Behavior |
| --- | --- |
| TELE_ARCH_MIGRATOR_DATABASE_URL | Reads the URL directly from the environment |
| TELE_ARCH_MIGRATOR_DATABASE_URL_FILE | Reads the URL from the named secret file |

Both variables set is an error. Both missing is an error. Empty values are an
error. DATABASE_URL and other application/runtime variables are ignored.
The URL must use the PostgreSQL URI scheme, declare user tele_arch_migrator,
and select database tele_arch. The server-side identity check remains
authoritative. No URL, password, or secret-file contents are printed.

- up applies pending migrations and creates history when necessary.
- status shows version, name, applied/pending state, applied timestamp, and
  execution duration without creating or changing history.
- version returns the maximum applied version or a message indicating that
  no migrations have been applied.

## Docker image

Build the image from the repository root:

~~~sh
docker build -f deploy/docker/db-migrate.Dockerfile -t tele-arch-db-migrate .
~~~

The builder uses Go 1.27 and compiles with CGO disabled, trimpath, and stripped
production linker flags. The final image uses a minimal distroless static
runtime and contains the executable and the db/migrations/ directory, but
not Go tooling or application source. It runs under UID/GID 65532.

Example:

~~~sh
docker run --rm --read-only \
  -e TELE_ARCH_MIGRATOR_DATABASE_URL_FILE=/run/secrets/migrator_database_url \
  -v /path/to/secret:/run/secrets/migrator_database_url:ro \
  tele-arch-db-migrate up
~~~

The image entrypoint points the CLI at /migrations. It does not require a
writable filesystem or temporary files. Compose runs this image as the
`db-migrate` one-shot job after PostgreSQL role bootstrap and before the
Platform key provisioner and database-backed application services. A migration
failure blocks those dependencies from starting.

## Testing

From db/migrate use:

~~~sh
go test ./...
go vet ./...
go build ./cmd/migrate
go mod tidy -diff
~~~

Catalog and CLI unit tests are database-independent. PostgreSQL integration
tests start a disposable Docker PostgreSQL instance when Docker is available,
or use TELE_ARCH_MIGRATION_TEST_DATABASE_URL for an explicitly disposable
tele_arch database. That URL must point to an isolated test database whose
admin connection is a superuser and which does not already contain the
migration role or history table. Tests create least-privilege
tele_arch_migrator credentials for Runner and remove test objects afterward.

When neither Docker nor the explicit test URL is available, the integration
test suite is skipped with a reason; this must not be reported as a successful
PostgreSQL test. Docker image build/runtime checks likewise require Docker.
