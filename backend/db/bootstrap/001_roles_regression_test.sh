#!/usr/bin/env bash
# PostgreSQL regression test for backend/db/bootstrap/001_roles.sql.
# Requires a disposable PostgreSQL test cluster and psql.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
BOOTSTRAP_SQL="$ROOT_DIR/backend/db/bootstrap/001_roles.sql"

: "${POSTGRES_USER:?set POSTGRES_USER to the bootstrap superuser}"
ADMIN_PASSWORD="${POSTGRES_PASSWORD:-${PGPASSWORD:-}}"
RUNTIME_PASSWORD="${DATABASE_PASSWORD:-runtime-regression-$$}"
SYSTEM_PASSWORD="${DATABASE_SYSTEM_PASSWORD:-system-regression-$$}"
MIGRATIONS_PASSWORD="${MIGRATIONS_PASSWORD:-migrator-regression-test}"
STAFF_PASSWORD="${STAFF_DATABASE_PASSWORD:-staff-regression-test}"
WORKER_PASSWORD="${WORKER_DATABASE_PASSWORD:-worker-regression-test}"
SUFFIX="$$"
CLEAN_DB="roles_clean_${SUFFIX}"
LEGACY_DB="roles_legacy_${SUFFIX}"

admin_psql() {
    PGPASSWORD="$ADMIN_PASSWORD" psql -X -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" "$@"
}
runtime_psql() {
    PGPASSWORD="$RUNTIME_PASSWORD" psql -X -v ON_ERROR_STOP=1 -U bible_runtime -d "$1" "${@:2}"
}
system_psql() {
    PGPASSWORD="$SYSTEM_PASSWORD" psql -X -v ON_ERROR_STOP=1 -U bible_system -d "$1" "${@:2}"
}
run_bootstrap() {
    admin_psql -d "$1" \
        -v runtime_password="$RUNTIME_PASSWORD" \
        -v system_password="$SYSTEM_PASSWORD" \
        -v migrations_password="$MIGRATIONS_PASSWORD" \
        -v staff_password="$STAFF_PASSWORD" \
        -v worker_password="$WORKER_PASSWORD" \
        -f "$BOOTSTRAP_SQL"
}
create_database() {
    admin_psql -d postgres -c "CREATE DATABASE $1" >/dev/null
}
drop_database() {
    admin_psql -d postgres -c "DROP DATABASE IF EXISTS $1 WITH (FORCE)" >/dev/null
}
cleanup() {
    drop_database "$CLEAN_DB" || true
    drop_database "$LEGACY_DB" || true
}
trap cleanup EXIT

for command in psql; do
    command -v "$command" >/dev/null || { echo "missing required command: $command" >&2; exit 1; }
done

# Scenario 1: a fresh database has no schema_migrations before bootstrap.
create_database "$CLEAN_DB"
if admin_psql -d "$CLEAN_DB" -Atqc "SELECT to_regclass('public.schema_migrations') IS NULL" | grep -qx f; then
    echo "expected a clean database without schema_migrations before bootstrap" >&2
    exit 1
fi
run_bootstrap "$CLEAN_DB"

# Create a future application table as bible_migrator. Default ACLs must still
# provide runtime CRUD and sequence usage for ordinary application objects.
admin_psql -d "$CLEAN_DB" <<'SQL'
SET ROLE bible_migrator;
CREATE TABLE public.roles_acl_regression (
    id BIGSERIAL PRIMARY KEY,
    value TEXT NOT NULL
);
RESET ROLE;
SQL

# Scenario 2: simulate a ledger created by an older bootstrap. Preserve its row
# and its historical over-broad grant; provisioning must normalize ACLs in place.
create_database "$LEGACY_DB"
admin_psql -d "$LEGACY_DB" <<'SQL'
CREATE TABLE public.schema_migrations (version BIGINT NOT NULL, dirty BOOLEAN NOT NULL);
INSERT INTO public.schema_migrations (version, dirty) VALUES (23, FALSE);

-- Reproduce the old bootstrap's direct table grant, column grants, and both
-- global and per-schema default grants to bible_runtime.
GRANT SELECT, INSERT, UPDATE, DELETE, TRUNCATE, REFERENCES, TRIGGER, MAINTAIN
    ON TABLE public.schema_migrations TO bible_runtime;
GRANT SELECT (version), INSERT (version, dirty), UPDATE (version), REFERENCES (version)
    ON TABLE public.schema_migrations TO bible_runtime;
ALTER DEFAULT PRIVILEGES FOR ROLE bible_migrator
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO bible_runtime;
ALTER DEFAULT PRIVILEGES FOR ROLE bible_migrator IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO bible_runtime;
SQL
run_bootstrap "$LEGACY_DB"

for db in "$CLEAN_DB" "$LEGACY_DB"; do
    system_role_flags="$(admin_psql -d "$db" -Atqc "
        SELECT NOT rolsuper
           AND rolbypassrls
           AND pg_has_role('bible_system', 'bible_runtime', 'USAGE')
           AND NOT pg_has_role('bible_runtime', 'bible_system', 'USAGE')
        FROM pg_roles WHERE rolname = 'bible_system'
    ")"
    [[ "$system_role_flags" == "t" ]] || {
        echo "$db: bible_system must be a non-superuser BYPASSRLS member of bible_runtime" >&2
        exit 1
    }

    owner_and_acl="$(admin_psql -d "$db" -Atqc "
        SELECT pg_get_userbyid(c.relowner) = 'bible_migrator'
           AND NOT has_table_privilege('bible_runtime', c.oid, 'SELECT')
           AND NOT has_table_privilege('bible_runtime', c.oid, 'INSERT')
           AND NOT has_table_privilege('bible_runtime', c.oid, 'UPDATE')
           AND NOT has_table_privilege('bible_runtime', c.oid, 'DELETE')
           AND NOT has_table_privilege('bible_runtime', c.oid, 'TRUNCATE')
           AND NOT has_table_privilege('bible_runtime', c.oid, 'REFERENCES')
           AND NOT has_table_privilege('bible_runtime', c.oid, 'TRIGGER')
           AND NOT has_table_privilege('bible_runtime', c.oid, 'MAINTAIN')
           AND NOT has_any_column_privilege('bible_runtime', c.oid, 'SELECT')
           AND NOT has_any_column_privilege('bible_runtime', c.oid, 'INSERT')
           AND NOT has_any_column_privilege('bible_runtime', c.oid, 'UPDATE')
           AND NOT has_any_column_privilege('bible_runtime', c.oid, 'REFERENCES')
        FROM pg_class c
        JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE n.nspname = 'public' AND c.relname = 'schema_migrations'
    ")"
    [[ "$owner_and_acl" == "t" ]] || {
        echo "$db: wrong schema_migrations owner or bible_runtime has table/column privileges" >&2
        exit 1
    }

    # BYPASSRLS must not bypass ordinary SQL privileges: the system login is
    # trusted for row visibility but still cannot read the migration ledger.
    if system_psql "$db" -c "SELECT * FROM public.schema_migrations" >/dev/null 2>&1; then
        echo "$db: bible_system unexpectedly read schema_migrations" >&2
        exit 1
    fi

    # Also attempt a real read as bible_runtime; ACL catalog assertions alone
    # are not the only check.
    for forbidden_sql in \
        "SELECT * FROM public.schema_migrations" \
        "INSERT INTO public.schema_migrations (version, dirty) VALUES (999, FALSE)" \
        "UPDATE public.schema_migrations SET dirty = TRUE" \
        "DELETE FROM public.schema_migrations" \
        "TRUNCATE TABLE public.schema_migrations"; do
        if runtime_psql "$db" -c "$forbidden_sql" >/dev/null 2>&1; then
            echo "$db: bible_runtime unexpectedly executed: $forbidden_sql" >&2
            exit 1
        fi
    done

    # Runtime CRUD must continue working on a normal table created by migrator.
    # Create one independently in each database (clean and legacy scenarios).
    admin_psql -d "$db" <<'SQL'
SET ROLE bible_migrator;
CREATE TABLE IF NOT EXISTS public.roles_acl_regression (
    id BIGSERIAL PRIMARY KEY,
    value TEXT NOT NULL
);
RESET ROLE;
SQL
    crud_result="$(runtime_psql "$db" -Atqc "
        INSERT INTO public.roles_acl_regression (value) VALUES ('before');
        UPDATE public.roles_acl_regression SET value = 'after' WHERE value = 'before';
        SELECT count(*) FROM public.roles_acl_regression WHERE value = 'after';
        DELETE FROM public.roles_acl_regression WHERE value = 'after';
    ")"
    [[ "$crud_result" == "1" ]] || {
        echo "$db: runtime CRUD returned unexpected result: $crud_result" >&2
        exit 1
    }


    default_acl="$(admin_psql -d "$db" -Atqc "
        SELECT has_table_privilege('bible_runtime', 'public.roles_acl_regression', 'SELECT')
           AND has_table_privilege('bible_runtime', 'public.roles_acl_regression', 'INSERT')
           AND has_table_privilege('bible_runtime', 'public.roles_acl_regression', 'UPDATE')
           AND has_table_privilege('bible_runtime', 'public.roles_acl_regression', 'DELETE')
           AND has_sequence_privilege('bible_runtime', 'public.roles_acl_regression_id_seq', 'USAGE')
    ")"
    [[ "$default_acl" == "t" ]] || {
        echo "$db: default CRUD/sequence privileges for normal application tables are missing" >&2
        exit 1
    }
done

legacy_version="$(admin_psql -d "$LEGACY_DB" -Atqc "SELECT version FROM public.schema_migrations")"
[[ "$legacy_version" == "23" ]] || {
    echo "legacy schema_migrations row was not preserved (version=$legacy_version)" >&2
    exit 1
}

# Re-running bootstrap must remain safe and preserve both ledger state and data.
run_bootstrap "$CLEAN_DB"
run_bootstrap "$LEGACY_DB"
legacy_version="$(admin_psql -d "$LEGACY_DB" -Atqc "SELECT version FROM public.schema_migrations")"
[[ "$legacy_version" == "23" ]] || {
    echo "repeat bootstrap changed migration state (version=$legacy_version)" >&2
    exit 1
}

for role in bible_staff bible_worker; do
    role_flags="$(admin_psql -d "$CLEAN_DB" -Atqc "
        SELECT rolcanlogin AND NOT rolsuper AND NOT rolcreatedb
           AND NOT rolcreaterole AND NOT rolinherit
           AND NOT rolreplication AND NOT rolbypassrls
        FROM pg_roles WHERE rolname = '$role'
    ")"
    [[ "$role_flags" == "t" ]] || {
        echo "$role must be a LOGIN role without elevated attributes or BYPASSRLS" >&2
        exit 1
    }
done

echo "PASS: clean install, legacy ledger, idempotency, runtime/system/staff/worker roles, ledger isolation and runtime CRUD checks"
