#!/usr/bin/env bash
set -Eeuo pipefail

ROOT_DIR="$(cd -- "$(dirname -- "$0")/../../../.." && pwd)"
BOOTSTRAP_SQL="$ROOT_DIR/backend/db/bootstrap/001_roles.sql"
KEY_BOOTSTRAP_SQL="$ROOT_DIR/backend/db/bootstrap/002_rls_context_keys.sql"

POSTGRES_IMAGE="${POSTGRES_IMAGE:-postgres:18-alpine}"
CONTAINER_NAME="postgres-roles-regression-$$"
ADMIN_PASSWORD="bootstrap-admin-test-password"
RUNTIME_PASSWORD="runtime-test-password"
SYSTEM_PASSWORD="preserved-system-test-password"
MIGRATIONS_PASSWORD="migrator-test-password"
STAFF_PASSWORD="staff-test-password"
WORKER_PASSWORD="worker-test-password"
RLS_CONTEXT_KEY_ID="regression-key-2026"
RLS_CONTEXT_SIGNING_KEY_HEX="1111111111111111111111111111111111111111111111111111111111111111"

command -v docker >/dev/null 2>&1 || {
    echo "ERROR: Docker is required to run the PostgreSQL role regression tests." >&2
    exit 1
}
[[ -f "$BOOTSTRAP_SQL" ]] || {
    echo "ERROR: bootstrap SQL not found: $BOOTSTRAP_SQL" >&2
    exit 1
}

cleanup() {
    docker rm -f "$CONTAINER_NAME" >/dev/null 2>&1 || true
}
trap cleanup EXIT

docker run --detach \
    --name "$CONTAINER_NAME" \
    --network none \
    --env POSTGRES_DB=bootstrap_legacy \
    --env POSTGRES_USER=bible_app \
    --env POSTGRES_PASSWORD="$ADMIN_PASSWORD" \
    "$POSTGRES_IMAGE" >/dev/null

ready=0
for attempt in $(seq 1 60); do
    if docker exec "$CONTAINER_NAME" pg_isready \
        --host=127.0.0.1 --port=5432 --username=bible_app --dbname=bootstrap_legacy \
        >/dev/null 2>&1; then
        ready=1
        break
    fi
    sleep 1
done
[[ "$ready" -eq 1 ]] || {
    echo "ERROR: PostgreSQL did not become ready." >&2
    exit 1
}

psql_admin() {
    local database="$1"
    shift
    docker exec -e "PGPASSWORD=$ADMIN_PASSWORD" "$CONTAINER_NAME" \
        psql --no-psqlrc --host=127.0.0.1 --username=bible_app \
        --dbname="$database" --set=ON_ERROR_STOP=1 "$@"
}

psql_runtime() {
    local database="$1"
    shift
    docker exec -e "PGPASSWORD=$RUNTIME_PASSWORD" "$CONTAINER_NAME" \
        psql --no-psqlrc --host=127.0.0.1 --username=bible_runtime \
        --dbname="$database" --set=ON_ERROR_STOP=1 "$@"
}
psql_system() {
    local database="$1"
    shift
    docker exec -e "PGPASSWORD=$SYSTEM_PASSWORD" "$CONTAINER_NAME" \
        psql --no-psqlrc --host=127.0.0.1 --username=bible_system \
        --dbname="$database" --set=ON_ERROR_STOP=1 "$@"
}

psql_staff() {
    local database="$1"
    shift
    docker exec -e "PGPASSWORD=$STAFF_PASSWORD" "$CONTAINER_NAME" \
        psql --no-psqlrc --host=127.0.0.1 --username=bible_staff \
        --dbname="$database" --set=ON_ERROR_STOP=1 "$@"
}

psql_worker() {
    local database="$1"
    shift
    docker exec -e "PGPASSWORD=$WORKER_PASSWORD" "$CONTAINER_NAME" \
        psql --no-psqlrc --host=127.0.0.1 --username=bible_worker \
        --dbname="$database" --set=ON_ERROR_STOP=1 "$@"
}

run_key_bootstrap() {
    local database="$1"
    local key_id="${2:-$RLS_CONTEXT_KEY_ID}"
    local key_hex="${3:-$RLS_CONTEXT_SIGNING_KEY_HEX}"
    docker exec -i \
        -e "PGPASSWORD=$MIGRATIONS_PASSWORD" \
        -e "RLS_CONTEXT_KEY_ID=$key_id" \
        -e "RLS_CONTEXT_SIGNING_KEY_HEX=$key_hex" \
        "$CONTAINER_NAME" psql --no-psqlrc --host=127.0.0.1 \
        --username=bible_migrator --dbname="$database" \
        --set=ON_ERROR_STOP=1 --file=- < "$KEY_BOOTSTRAP_SQL"
}

run_bootstrap() {
    local database="$1"
    docker exec -i -e "PGPASSWORD=$ADMIN_PASSWORD" "$CONTAINER_NAME" \
        psql --no-psqlrc --host=127.0.0.1 --username=bible_app \
        --dbname="$database" \
        --set=bootstrap_user=bible_app \
        --set=runtime_password="$RUNTIME_PASSWORD" \
        --set=system_password="$SYSTEM_PASSWORD" \
        --set=migrations_password="$MIGRATIONS_PASSWORD" \
        --set=staff_password="$STAFF_PASSWORD" \
        --set=worker_password="$WORKER_PASSWORD" \
        --file=- < "$BOOTSTRAP_SQL"
}

assert_sql_true() {
    local database="$1"
    local description="$2"
    local query="$3"
    local result
    result="$(psql_admin "$database" --tuples-only --no-align --command "$query" | tr -d '[:space:]')"
    [[ "$result" == "t" ]] || {
        echo "ERROR: $description (query result: $result)" >&2
        exit 1
    }
    echo "PASS: $description"
}

assert_ledger_private() {
    local database="$1"
    assert_sql_true "$database" "bible_migrator owns schema_migrations and bible_runtime has no table or column privileges" "
        SELECT
            pg_get_userbyid(c.relowner) = 'bible_migrator'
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
        WHERE c.oid = 'public.schema_migrations'::regclass
    "
    if psql_runtime "$database" --tuples-only --no-align \
        --command "SELECT version FROM public.schema_migrations" >/dev/null 2>&1; then
        echo "ERROR: bible_runtime unexpectedly read schema_migrations." >&2
        exit 1
    fi
    if psql_system "$database" --tuples-only --no-align \
        --command "SELECT version FROM public.schema_migrations" >/dev/null 2>&1; then
        echo "ERROR: bible_system unexpectedly read schema_migrations." >&2
        exit 1
    fi
    echo "PASS: runtime and system roles cannot read schema_migrations"
}

assert_table_owner() {
    local database="$1"
    local table="$2"
    assert_sql_true "$database" "bible_migrator owns public.$table" "
        SELECT pg_get_userbyid(relowner) = 'bible_migrator'
        FROM pg_class
        WHERE oid = 'public.$table'::regclass
    "
}

test_runtime_dml() {
    local database="$1"
    local table="$2"

    psql_runtime "$database" --command \
        "INSERT INTO public.$table(marker) VALUES ('runtime-inserted')"
    psql_runtime "$database" --command \
        "UPDATE public.$table SET marker = 'runtime-updated' WHERE marker = 'runtime-inserted'"
    assert_sql_true "$database" "bible_runtime cannot read identity sequence values on public.$table" \
        "SELECT NOT has_sequence_privilege('bible_runtime', pg_get_serial_sequence('public.$table', 'id'), 'SELECT')"
    local stored
    stored="$(psql_runtime "$database" --tuples-only --no-align --command \
        "SELECT marker FROM public.$table WHERE marker = 'runtime-updated'")"
    [[ "$stored" == "runtime-updated" ]] || {
        echo "ERROR: runtime SELECT/UPDATE failed on public.$table." >&2
        exit 1
    }
    echo "PASS: bible_runtime can INSERT, SELECT and UPDATE the pre-existing public.$table"
}

create_post_bootstrap_fixture() {
    local database="$1"
    local table="$2"
    psql_admin "$database" --command "
        SET ROLE bible_migrator;
        CREATE TABLE public.$table (
            id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
            marker TEXT NOT NULL
        );
        RESET ROLE;
    "
    assert_table_owner "$database" "$table"
    assert_sql_true "$database" "new migration objects receive no implicit runtime privileges" "
        SELECT
            NOT has_table_privilege('bible_runtime', 'public.$table', 'SELECT')
            AND NOT has_table_privilege('bible_runtime', 'public.$table', 'INSERT')
            AND NOT has_table_privilege('bible_runtime', 'public.$table', 'UPDATE')
            AND NOT has_table_privilege('bible_runtime', 'public.$table', 'DELETE')
            AND NOT has_sequence_privilege('bible_runtime', 'public.${table}_id_seq', 'USAGE')
    "
}

echo "Scenario 1/2: existing schema_migrations created with the previous broad ACLs."

# Create an already-provisioned compatibility login. Its password, role flags,
# and membership must survive every bootstrap invocation unchanged.
psql_admin bootstrap_legacy --command "
    CREATE ROLE bible_runtime LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS PASSWORD 'legacy-runtime-password';
    CREATE ROLE bible_system LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE INHERIT NOREPLICATION BYPASSRLS PASSWORD '$SYSTEM_PASSWORD';
    GRANT bible_runtime TO bible_system;
    GRANT CONNECT ON DATABASE bootstrap_legacy TO bible_system;
"
SYSTEM_ROLE_BEFORE="$(psql_admin bootstrap_legacy --tuples-only --no-align --command "
    SELECT concat_ws('|', rolpassword, rolsuper, rolcreatedb, rolcreaterole, rolinherit, rolreplication, rolbypassrls)
    FROM pg_authid WHERE rolname = 'bible_system'
")"
SYSTEM_MEMBERSHIP_BEFORE="$(psql_admin bootstrap_legacy --tuples-only --no-align --command "
    SELECT pg_has_role('bible_system', 'bible_runtime', 'MEMBER')
")"
SYSTEM_DB_PRIVS_BEFORE="$(psql_admin bootstrap_legacy --tuples-only --no-align --command "
    SELECT concat_ws('|',
        has_database_privilege('bible_system', 'bootstrap_legacy', 'CONNECT'),
        has_database_privilege('bible_system', 'bootstrap_legacy', 'CREATE'),
        has_database_privilege('bible_system', 'bootstrap_legacy', 'TEMP')
    )
")"

psql_admin bootstrap_legacy --command "
    CREATE ROLE bible_migrator LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS PASSWORD 'legacy-migrator-password';
    ALTER SCHEMA public OWNER TO bible_migrator;
    SET ROLE bible_migrator;
    ALTER DEFAULT PRIVILEGES IN SCHEMA public
        GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO bible_runtime;
    CREATE TABLE public.schema_migrations (
        version BIGINT NOT NULL PRIMARY KEY,
        dirty BOOLEAN NOT NULL
    );
    INSERT INTO public.schema_migrations(version, dirty) VALUES (41, FALSE);
    GRANT ALL PRIVILEGES ON TABLE public.schema_migrations TO bible_runtime;
    GRANT SELECT (version), UPDATE (dirty) ON TABLE public.schema_migrations TO bible_runtime;
    CREATE TABLE public.bootstrap_existing_fixture (
        id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
        marker TEXT NOT NULL
    );
    INSERT INTO public.bootstrap_existing_fixture(marker) VALUES ('preserved-row');
    GRANT SELECT ON SEQUENCE public.bootstrap_existing_fixture_id_seq TO bible_runtime;
    RESET ROLE;
"

run_bootstrap bootstrap_legacy
SYSTEM_ROLE_AFTER="$(psql_admin bootstrap_legacy --tuples-only --no-align --command "
    SELECT concat_ws('|', rolpassword, rolsuper, rolcreatedb, rolcreaterole, rolinherit, rolreplication, rolbypassrls)
    FROM pg_authid WHERE rolname = 'bible_system'
")"
SYSTEM_MEMBERSHIP_AFTER="$(psql_admin bootstrap_legacy --tuples-only --no-align --command "
    SELECT pg_has_role('bible_system', 'bible_runtime', 'MEMBER')
")"
SYSTEM_DB_PRIVS_AFTER="$(psql_admin bootstrap_legacy --tuples-only --no-align --command "
    SELECT concat_ws('|',
        has_database_privilege('bible_system', 'bootstrap_legacy', 'CONNECT'),
        has_database_privilege('bible_system', 'bootstrap_legacy', 'CREATE'),
        has_database_privilege('bible_system', 'bootstrap_legacy', 'TEMP')
    )
")"
[[ "$SYSTEM_ROLE_AFTER" == "$SYSTEM_ROLE_BEFORE" && "$SYSTEM_MEMBERSHIP_AFTER" == "$SYSTEM_MEMBERSHIP_BEFORE" && "$SYSTEM_DB_PRIVS_AFTER" == "$SYSTEM_DB_PRIVS_BEFORE" ]] || {
    echo "bible_system password, role flags, membership, or effective database privileges changed during bootstrap" >&2
    exit 1
}
assert_sql_true bootstrap_legacy "bible_system is a non-superuser BYPASSRLS member of runtime only" "
    SELECT NOT system_role.rolsuper
       AND system_role.rolbypassrls
       AND pg_has_role('bible_system', 'bible_runtime', 'USAGE')
       AND NOT pg_has_role('bible_runtime', 'bible_system', 'USAGE')
    FROM pg_roles system_role WHERE rolname = 'bible_system'
"
assert_ledger_private bootstrap_legacy
assert_table_owner bootstrap_legacy bootstrap_existing_fixture
assert_sql_true bootstrap_legacy "existing schema_migrations data is preserved" \
    "SELECT version = 41 AND dirty = FALSE FROM public.schema_migrations"
test_runtime_dml bootstrap_legacy bootstrap_existing_fixture
create_post_bootstrap_fixture bootstrap_legacy bootstrap_new_fixture

echo "Repeat bootstrap on the legacy database to verify idempotence."
run_bootstrap bootstrap_legacy
SYSTEM_ROLE_REPEAT="$(psql_admin bootstrap_legacy --tuples-only --no-align --command "
    SELECT concat_ws('|', rolpassword, rolsuper, rolcreatedb, rolcreaterole, rolinherit, rolreplication, rolbypassrls)
    FROM pg_authid WHERE rolname = 'bible_system'
")"
SYSTEM_DB_PRIVS_REPEAT="$(psql_admin bootstrap_legacy --tuples-only --no-align --command "
    SELECT concat_ws('|',
        has_database_privilege('bible_system', 'bootstrap_legacy', 'CONNECT'),
        has_database_privilege('bible_system', 'bootstrap_legacy', 'CREATE'),
        has_database_privilege('bible_system', 'bootstrap_legacy', 'TEMP')
    )
")"
[[ "$SYSTEM_ROLE_REPEAT" == "$SYSTEM_ROLE_BEFORE" && "$SYSTEM_DB_PRIVS_REPEAT" == "$SYSTEM_DB_PRIVS_BEFORE" ]] || {
    echo "repeated bootstrap changed bible_system compatibility privileges" >&2
    exit 1
}
assert_ledger_private bootstrap_legacy
assert_sql_true bootstrap_legacy "legacy schema_migrations data survives a repeated bootstrap" \
    "SELECT version = 41 AND dirty = FALSE FROM public.schema_migrations"
test_runtime_dml bootstrap_legacy bootstrap_new_fixture

echo "Scenario 2/2: clean database with no schema_migrations table."

psql_admin bootstrap_legacy --command "CREATE DATABASE bootstrap_clean OWNER bible_app"
run_bootstrap bootstrap_clean
assert_ledger_private bootstrap_clean
assert_sql_true bootstrap_clean "bootstrap created the empty golang-migrate ledger with the expected columns" "
    SELECT
        count(*) = 2
        AND bool_and(
            (attname = 'version' AND atttypid = 'bigint'::regtype)
            OR (attname = 'dirty' AND atttypid = 'boolean'::regtype)
        )
    FROM pg_attribute
    WHERE attrelid = 'public.schema_migrations'::regclass
      AND attnum > 0
      AND NOT attisdropped
"
create_post_bootstrap_fixture bootstrap_clean bootstrap_clean_fixture

echo "Repeat bootstrap on the clean-install database to verify idempotence."
run_bootstrap bootstrap_clean
assert_ledger_private bootstrap_clean
assert_sql_true bootstrap_clean "clean-install ledger remains empty and intact" \
    "SELECT count(*) = 0 FROM public.schema_migrations"
test_runtime_dml bootstrap_clean bootstrap_clean_fixture

# Staff and worker are separate LOGIN principals with no elevated flags,
# no inherited membership, and no blanket access to existing application data.
for role in bible_staff bible_worker; do
    assert_sql_true bootstrap_legacy "$role is a restricted non-BYPASSRLS login" "
        SELECT rolcanlogin AND NOT rolsuper AND NOT rolcreatedb
           AND NOT rolcreaterole AND NOT rolinherit
           AND NOT rolreplication AND NOT rolbypassrls
           AND NOT pg_has_role('$role', 'bible_runtime', 'MEMBER')
           AND NOT pg_has_role('$role', 'bible_system', 'MEMBER')
           AND NOT has_table_privilege('$role', 'public.schema_migrations', 'SELECT')
        FROM pg_roles WHERE rolname = '$role'
    "
done

[[ "$(psql_staff bootstrap_legacy --tuples-only --no-align --command 'SELECT session_user')" == "bible_staff" ]]
[[ "$(psql_worker bootstrap_legacy --tuples-only --no-align --command 'SELECT session_user')" == "bible_worker" ]]

# Seeding must be rejected while the migration ledger is still at v41.
if seed_error="$(run_key_bootstrap bootstrap_legacy 2>&1)"; then
    echo "key bootstrap unexpectedly succeeded before migration 000049" >&2
    exit 1
fi
grep -Fq "migration 000049_signed_rls_context must be clean before key seeding" <<< "$seed_error" || {
    echo "key bootstrap failed before v49 for an unexpected reason" >&2
    exit 1
}
echo "PASS: RLS key bootstrap is blocked before migration 000049."

# The isolated regression fixture now represents a clean migration-49 database.
psql_admin bootstrap_legacy --command "UPDATE public.schema_migrations SET version = 49, dirty = FALSE"

# Exercise key bootstrap against the same table shape as migration 000049.
psql_admin bootstrap_legacy --command "
    SET ROLE bible_migrator;
    CREATE SCHEMA rls_private AUTHORIZATION bible_migrator;
    CREATE TABLE rls_private.rls_context_signing_keys (
        key_id TEXT PRIMARY KEY,
        verification_key BYTEA NOT NULL,
        not_before TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
        verify_until TIMESTAMPTZ,
        created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
    );
    RESET ROLE;
"
run_key_bootstrap bootstrap_legacy
run_key_bootstrap bootstrap_legacy
assert_sql_true bootstrap_legacy "RLS verification key installed and inaccessible to application principals" "
    SELECT count(*) = 1
       AND bool_and(verification_key = decode('$RLS_CONTEXT_SIGNING_KEY_HEX', 'hex'))
       AND NOT has_table_privilege('bible_runtime', 'rls_private.rls_context_signing_keys', 'SELECT')
       AND NOT has_table_privilege('bible_staff', 'rls_private.rls_context_signing_keys', 'SELECT')
       AND NOT has_table_privilege('bible_worker', 'rls_private.rls_context_signing_keys', 'SELECT')
    FROM rls_private.rls_context_signing_keys
"
if run_key_bootstrap bootstrap_legacy "$RLS_CONTEXT_KEY_ID" "2222222222222222222222222222222222222222222222222222222222222222"; then
    echo "key bootstrap unexpectedly replaced material for an existing key ID" >&2
    exit 1
fi
run_key_bootstrap bootstrap_legacy "rotated-regression-key" "3333333333333333333333333333333333333333333333333333333333333333"
assert_sql_true bootstrap_legacy "key rotation preserves the old key and adds the new verification key" "
    SELECT count(*) = 2
    FROM rls_private.rls_context_signing_keys
"

echo "All PostgreSQL role and key-bootstrap regression scenarios passed."
