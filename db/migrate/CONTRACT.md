# PostgreSQL Migration Engine — API Contract

Status: foundation contract for TASK B. The catalog and PostgreSQL runner
implementations are delivered in separate follow-up tasks. This document and
the shared types in this module are the compatibility boundary between them.

## 1. Module and dependency direction

Module: github.com/Quantum103/Tele_arch/db/migrate

The module uses the repository Go version (1.27.0) and the same pgx version
already used by the services (github.com/jackc/pgx/v5 v5.13.0).

Repository layout:

    db/
      migrate/
        go.mod
        go.sum
        CONTRACT.md
        catalog/
        postgres/
        cmd/
          migrate/
      migrations/

Dependency direction is one-way:

- catalog is filesystem/SQL-metadata logic and has no PostgreSQL dependency.
- postgres imports catalog and pgx; it owns database execution and history.
- cmd/migrate composes both packages and owns CLI/environment parsing.
- Application services and SQL repositories do not import the migration engine.

SQL migration files are stored in the repository-level db/migrations/
directory, outside the Go module. No sample or placeholder business migration
is permitted.

## 2. Migration file format

Only versioned, up-only files are supported:

    NNNNNN_lowercase_snake_case_name.up.sql

The version is exactly six decimal digits and must be greater than zero. The
name must be lowercase ASCII snake_case, start with a letter, and contain
non-empty alphanumeric segments separated by single underscores. Examples:

- 000001_create_platform_schema.up.sql
- 000002_create_auth_schema.up.sql

Down migrations, unversioned SQL, duplicate numeric versions, malformed names,
and SQL files that do not match this format are rejected. Non-SQL files and
subdirectories are ignored. An empty migration directory is valid and produces
an empty catalog.

Versions are compared numerically, not lexicographically. LoadDir returns
migrations in ascending version order and rejects duplicate versions even when
the filenames differ.

The catalog filename API is:

    func ParseFilename(filename string) (version int64, name string, err error)
    func LoadDir(dir string) ([]Migration, error)
    func Checksum(sql string) string
    func ValidateHistory(migrations []Migration, applied []AppliedMigration) error
    func CalculateStatus(migrations []Migration, applied []AppliedMigration) ([]MigrationStatus, error)

LoadDir reads only direct regular files in the supplied directory. It must
reject invalid UTF-8, NUL bytes, whitespace/comment-only files, invalid
filenames, duplicate versions, and known transaction-incompatible SQL.
SQL syntax errors that require PostgreSQL's parser are reported by PostgreSQL
during execution and cause the current migration transaction to roll back.

## 3. Shared catalog models

The public models are defined in catalog/types.go:

- Migration: Version int64, Name string, Filename string, SQL string,
  Checksum string.
- AppliedMigration: Version int64, Name string, Checksum string,
  AppliedAt time.Time, ExecutionDuration time.Duration.
- MigrationStatus: embeds Migration; exposes Applied bool,
  AppliedAt *time.Time, and ExecutionDuration time.Duration.

Pending migrations have Applied == false, nil AppliedAt, and a zero
execution duration. Applied migrations expose the timestamp and duration from
the history table.

Catalog errors are exported sentinels in catalog/errors.go. Implementations
must wrap them with %w so callers can use errors.Is.

## 4. Checksum and immutable history rules

Checksum computes SHA-256 over the exact bytes of the SQL file represented
by the Go string and returns 64 lowercase hexadecimal characters. It must not
trim whitespace, normalize line endings, rewrite encoding, or include filename
metadata in the digest.

History validation is strict:

1. Every applied version must have exactly one discovered migration file.
2. The discovered filename's name must match the name stored in history.
3. The exact SQL checksum must match the checksum stored in history.
4. Duplicate versions in applied history are treated as corrupt history.
5. A missing applied file, changed name, or changed checksum is a hard error;
   the runner must stop before applying any pending migration.
6. Pending migrations are allowed and are not an error.

ValidateHistory checks these rules. CalculateStatus validates history first,
then returns one status per discovered migration in numeric order.

The engine never edits or deletes migration files and does not implement
automatic destructive rollback.

## 5. Transaction compatibility

The first engine version supports only transaction-compatible migrations.
Each migration is executed in its own PostgreSQL transaction:

1. Begin a transaction.
2. Execute the complete migration SQL body.
3. Restore the transaction's effective role to the authenticated
   tele_arch_migrator identity with RESET ROLE. This is required even when
   the migration leaves an approved SET LOCAL ROLE active.
4. Insert the migration version, name, checksum, timestamp, and measured
   execution duration into the history table in the same transaction.
5. Commit.

Any SQL or history-write failure rolls back both the migration and its history
record. The runner must execute a multi-statement migration body using pgx's
simple-protocol execution mode while retaining the explicit surrounding
transaction.

Migration files must not issue transaction-control statements (BEGIN,
COMMIT, ROLLBACK, SAVEPOINT, RELEASE SAVEPOINT) and must not use PostgreSQL
operations that cannot run inside a transaction, including CREATE/DROP
DATABASE, CREATE/DROP TABLESPACE, VACUUM, ALTER SYSTEM, CREATE/DROP INDEX
CONCURRENTLY, REINDEX ... CONCURRENTLY, or REFRESH MATERIALIZED VIEW
CONCURRENTLY. Known unsupported constructs must be rejected before execution.

Migrations may use SET LOCAL ROLE only for the provisioned non-login owner
roles auth_owner, user_owner, lessons_owner, platform_owner,
platform_context_verifier, and platform_audit_writer. This is scoped to the
runner's explicit per-migration transaction; session_user remains
tele_arch_migrator and PostgreSQL restores current_user at transaction end.
RESET ROLE is allowed within that transaction. Session-level SET ROLE,
SET SESSION AUTHORIZATION, SET LOCAL SESSION AUTHORIZATION, and
RESET SESSION AUTHORIZATION remain forbidden. Bootstrap must grant the
migration role SET membership only for the approved owner roles.
PostgreSQL syntax/permission/runtime failures must be returned with migration
version and filename context.

## 6. Migration history table

The runner creates this service table on first up, using the validated
migration connection:

public.tele_arch_schema_migrations

The table is owned by tele_arch_migrator and has this logical structure:

| Column | PostgreSQL type | Required behavior |
| --- | --- | --- |
| version | BIGINT PRIMARY KEY | Positive, unique migration version |
| name | TEXT NOT NULL | Filename migration name |
| checksum | CHAR(64) NOT NULL | Lowercase SHA-256 hex |
| applied_at | TIMESTAMPTZ NOT NULL | Database-generated application timestamp |
| execution_duration_ns | BIGINT NOT NULL | Non-negative duration in nanoseconds |

The runner must verify that an existing history table is compatible and owned
by the migration role; it must not silently adopt or rewrite a table owned by
another role. History rows are append-only and are never silently updated or
deleted. Go's time.Duration maps to/from execution_duration_ns.

If the history table does not yet exist, status reports all discovered
migrations as pending and version reports no current version. These
read-only commands must not create the history table.

## 7. PostgreSQL runner API and ownership

The public runner contract is:

    type Config struct {
        ExpectedDatabase string
        ExpectedRole     string
        AdvisoryLockKey  int64
        LockPollInterval time.Duration
    }

    func DefaultConfig() Config

    func NewRunner(ctx context.Context, conn *pgx.Conn, cfg Config) (*Runner, error)

    func (r *Runner) Up(ctx context.Context, migrations []catalog.Migration) error
    func (r *Runner) Status(ctx context.Context, migrations []catalog.Migration) ([]catalog.MigrationStatus, error)
    func (r *Runner) Version(ctx context.Context) (version int64, found bool, err error)
    func (r *Runner) Close(ctx context.Context) error

The connection passed to NewRunner must be a dedicated *pgx.Conn, not a
shared pool connection and not a connection used by a runtime service. On
successful construction, ownership transfers to the Runner; callers must call
Close. If construction fails, the caller retains responsibility for closing
the connection.

NewRunner validates the active PostgreSQL session before any migration
work. It checks current_user, current_database(), pg_roles.rolbypassrls,
and pg_roles.rolsuper. The defaults are database tele_arch, role
tele_arch_migrator, and a stable project-specific advisory-lock key.
Any mismatch or elevated role attribute is fatal.

The runner API is deliberately serial: do not call its methods concurrently.
The migration CLI creates one runner per process.

## 8. Advisory lock lifecycle

Up acquires a PostgreSQL session-level advisory lock using the dedicated
connection and the configured bigint key. The lock is held from before history
inspection until all pending migrations have completed or the run has failed.
It is not an xact-level lock and must not be acquired through another pooled
connection.

Lock acquisition must be cancellation-aware (polling pg_try_advisory_lock
using the same session is the agreed implementation). The configured poll
interval defaults to 250 ms.

The lock is released on success, SQL error, context cancellation, and panic.
Cleanup must use a bounded context independent of the cancelled request
context. If explicit unlock fails or the connection is unusable, close the
session so PostgreSQL releases its session lock. A process/connection crash
also releases the lock server-side. Close is idempotent and ensures the
owned connection is closed.

## 9. CLI boundary (later task)

The command is planned at db/migrate/cmd/migrate and exposes only:

- migrate up
- migrate status
- migrate version

The CLI loads migrations from db/migrations/, reads only
TELE_ARCH_MIGRATOR_DATABASE_URL or TELE_ARCH_MIGRATOR_DATABASE_URL_FILE,
and connects exclusively as tele_arch_migrator. It must never log the DSN or
password. The Docker image will include both the executable and SQL migration
directory.

This foundation task does not implement CLI parsing, database URL loading,
Docker packaging, or migrations themselves.

## 10. Scope and compatibility rules for parallel implementation

The catalog implementation task may add implementation and tests under
catalog/. The PostgreSQL runner task may add implementation and tests under
postgres/. Both tasks may add tests in their owned package directories.

Neither task may:

- change public type names, field types, method/function signatures, sentinels,
  history-table name/columns, lock key, or the rules in this contract;
- modify go.work, this CONTRACT.md, or the other task's package;
- add fake/example business migrations;
- edit docker-compose, environment examples, bootstrap SQL, database audit/ERD,
  or existing SQL repositories.

If a contract correction is essential, stop and request reconciliation rather
than silently changing the shared API.
