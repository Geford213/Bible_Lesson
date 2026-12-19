#!/usr/bin/env bash
set -Eeuo pipefail

ROOT_DIR="$(cd -- "$(dirname -- "$0")/../../../.." && pwd)"
BOOTSTRAP_SQL="$ROOT_DIR/backend/db/bootstrap/001_roles.sql"

POSTGRES_IMAGE="${POSTGRES_IMAGE:-postgres:18-alpine}"
CONTAINER_NAME="postgres-roles-regression-$$"
ADMIN_PASSWORD="bootstrap-admin-test-password"
RUNTIME_PASSWORD="runtime-test-password"
SYSTEM_PASSWORD="system-test-password"
MIGRATIONS_PASSWORD="migrator-test-password"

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

run_bootstrap() {
    local database="$1"
    docker exec -i -e "PGPASSWORD=$ADMIN_PASSWORD" "$CONTAINER_NAME" \
        psql --no-psqlrc --host=127.0.0.1 --username=bible_app \
        --dbname="$database" \
        --set=bootstrap_user=bible_app \
        --set=runtime_password="$RUNTIME_PASSWORD" \
        --set=system_password="$SYSTEM_PASSWORD" \
        --set=migrations_password="$MIGRATIONS_PASSWORD" \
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

psql_admin bootstrap_legacy --command "
    CREATE ROLE bible_runtime LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS PASSWORD 'legacy-runtime-password';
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

echo "All PostgreSQL least-privilege regression scenarios passed."
