#!/usr/bin/env bash
set -euo pipefail

: "${CI_POSTGRES_IMAGE:?CI_POSTGRES_IMAGE is required}"
: "${MIGRATIONS_DATABASE_URL:?MIGRATIONS_DATABASE_URL is required}"
: "${PLATFORM_EVENTING_RUNTIME_TEST_DATABASE_URL:?PLATFORM_EVENTING_RUNTIME_TEST_DATABASE_URL is required}"
: "${PLATFORM_EVENTING_SYSTEM_TEST_DATABASE_URL:?PLATFORM_EVENTING_SYSTEM_TEST_DATABASE_URL is required}"
: "${PLATFORM_EVENTING_INTEGRATION_REQUIRED:?PLATFORM_EVENTING_INTEGRATION_REQUIRED is required}"

if [[ "$PLATFORM_EVENTING_INTEGRATION_REQUIRED" != "1" ]]; then
  echo "ERROR: mandatory Eventing integration job must set PLATFORM_EVENTING_INTEGRATION_REQUIRED=1."
  exit 1
fi
if [[ "$PLATFORM_EVENTING_RUNTIME_TEST_DATABASE_URL" == "$PLATFORM_EVENTING_SYSTEM_TEST_DATABASE_URL" ]]; then
  echo "ERROR: runtime and system integration tests must use separate role-specific URLs."
  exit 1
fi

run_psql() {
  local database_url="$1"
  shift
  docker run --rm --network host "$CI_POSTGRES_IMAGE" \
    psql "$database_url" -X -v ON_ERROR_STOP=1 "$@"
}

echo "Checking that migrations and the isolated role split are ready before tests."
migration_state="$(run_psql "$MIGRATIONS_DATABASE_URL" -Atc \
  "SELECT version::text || ':' || dirty::text FROM public.schema_migrations")"
if [[ "$migration_state" != "48:false" ]]; then
  echo "ERROR: expected clean migration version 48, got '$migration_state'."
  exit 1
fi

runtime_identity="$(run_psql "$PLATFORM_EVENTING_RUNTIME_TEST_DATABASE_URL" -Atc \
  "SELECT current_user || '|' || current_database()")"
system_identity="$(run_psql "$PLATFORM_EVENTING_SYSTEM_TEST_DATABASE_URL" -Atc \
  "SELECT current_user || '|' || current_database()")"
if [[ "$runtime_identity" != "bible_runtime|bible_platform_eventing_test" ]]; then
  echo "ERROR: runtime URL is not the isolated bible_runtime test connection: $runtime_identity"
  exit 1
fi
if [[ "$system_identity" != "bible_system|bible_platform_eventing_test" ]]; then
  echo "ERROR: system URL is not the isolated bible_system test connection: $system_identity"
  exit 1
fi

runtime_server="$(run_psql "$PLATFORM_EVENTING_RUNTIME_TEST_DATABASE_URL" -Atc \
  "SELECT inet_server_addr()::text || '|' || inet_server_port()::text || '|' || pg_postmaster_start_time()::text")"
system_server="$(run_psql "$PLATFORM_EVENTING_SYSTEM_TEST_DATABASE_URL" -Atc \
  "SELECT inet_server_addr()::text || '|' || inet_server_port()::text || '|' || pg_postmaster_start_time()::text")"
if [[ "$runtime_server" != "$system_server" ]]; then
  echo "ERROR: runtime and system role URLs do not point to the same PostgreSQL database instance."
  exit 1
fi

schema_flags="$(run_psql "$PLATFORM_EVENTING_SYSTEM_TEST_DATABASE_URL" -Atc \
  "SELECT count(*) = 5
   FROM unnest(ARRAY[
     'platform_event_aggregate_sequences',
     'platform_event_outbox',
     'platform_event_outbox_targets',
     'platform_event_deliveries',
     'platform_event_inbox'
   ]) AS required(table_name)
   WHERE to_regclass('public.' || required.table_name) IS NOT NULL")"
if [[ "$schema_flags" != "t" ]]; then
  echo "ERROR: migration 000048 schema is incomplete."
  exit 1
fi

role_flags="$(run_psql "$PLATFORM_EVENTING_SYSTEM_TEST_DATABASE_URL" -Atc \
  "SELECT runtime.rolbypassrls = FALSE
      AND runtime.rolsuper = FALSE
      AND system.rolbypassrls = TRUE
      AND system.rolsuper = FALSE
      AND system.rolinherit = TRUE
      AND pg_has_role('bible_system', 'bible_runtime', 'USAGE')
      AND NOT pg_has_role('bible_runtime', 'bible_system', 'USAGE')
   FROM pg_roles runtime
   CROSS JOIN pg_roles system
   WHERE runtime.rolname = 'bible_runtime'
     AND system.rolname = 'bible_system'")"
if [[ "$role_flags" != "t" ]]; then
  echo "ERROR: bible_runtime / bible_system role attributes or membership are not ready."
  exit 1
fi

if run_psql "$PLATFORM_EVENTING_RUNTIME_TEST_DATABASE_URL" \
    -c "SELECT event_id FROM public.platform_event_outbox LIMIT 0" >/dev/null 2>&1; then
  echo "ERROR: bible_runtime unexpectedly has direct Outbox read access."
  exit 1
fi
if run_psql "$PLATFORM_EVENTING_SYSTEM_TEST_DATABASE_URL" \
    -c "SELECT event_id FROM public.platform_event_outbox LIMIT 0" >/dev/null 2>&1; then
  :
else
  echo "ERROR: bible_system cannot read the Eventing Outbox."
  exit 1
fi

echo "Migration 000048, test database identity and real PostgreSQL roles are ready."
echo "Running mandatory PostgreSQL Eventing integration tests with the race detector."
(
  cd backend
  go test -race -p=4 -parallel=4 -count=1 -run '^TestPostgresEventingIntegration$' -v \
    ./internal/platform/eventing/adapters/postgres
)
