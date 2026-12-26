#!/usr/bin/env bash
set -euo pipefail

: "${CI_POSTGRES_IMAGE:?CI_POSTGRES_IMAGE is required}"
: "${CI_MIGRATE_IMAGE:?CI_MIGRATE_IMAGE is required}"
: "${TEST_DATABASE_URL:?TEST_DATABASE_URL is required}"
: "${MIGRATIONS_DATABASE_URL:?MIGRATIONS_DATABASE_URL is required}"
: "${RUNTIME_DATABASE_URL:?RUNTIME_DATABASE_URL is required}"
: "${SYSTEM_DATABASE_URL:?SYSTEM_DATABASE_URL is required}"
: "${GITHUB_WORKSPACE:?GITHUB_WORKSPACE is required}"

run_psql() {
  docker run --rm --network host "$CI_POSTGRES_IMAGE" psql "$@"
}

run_migrate() {
  docker run --rm --network host \
    -v "$GITHUB_WORKSPACE/backend/db/migrations:/migrations:ro" \
    "$CI_MIGRATE_IMAGE" \
    -path=/migrations \
    -database "$MIGRATIONS_DATABASE_URL" \
    "$@"
}

assert_schema_and_privileges() {
  docker run --rm --network host \
    -v "$GITHUB_WORKSPACE/backend/db/testdata:/fixtures:ro" \
    "$CI_POSTGRES_IMAGE" \
    psql "$TEST_DATABASE_URL" -v ON_ERROR_STOP=1 \
      -f /fixtures/platform_eventing_migration_assert.sql

  # Verify the actual login roles can read only the surfaces assigned above.
  run_psql "$SYSTEM_DATABASE_URL" -v ON_ERROR_STOP=1 -Atc \
    "SELECT count(*) FROM public.platform_event_outbox;
     SELECT count(*) FROM public.platform_event_outbox_targets;
     SELECT count(*) FROM public.platform_event_deliveries;
     SELECT count(*) FROM public.platform_event_inbox" >/dev/null

  for table in platform_event_outbox platform_event_outbox_targets \
               platform_event_deliveries platform_event_inbox; do
    if run_psql "$RUNTIME_DATABASE_URL" -v ON_ERROR_STOP=1 \
        -c "SELECT * FROM public.$table LIMIT 0" >/dev/null 2>&1; then
      echo "ERROR: bible_runtime unexpectedly read public.$table"
      exit 1
    fi
  done
}

version_before="$(run_psql "$TEST_DATABASE_URL" -v ON_ERROR_STOP=1 -Atc \
  "SELECT version::text || ':' || dirty::text FROM public.schema_migrations")"
if [ "$version_before" != "48:false" ]; then
  echo "ERROR: Eventing migration check requires an isolated database at 48:false, got $version_before"
  exit 1
fi

echo "Checking migration 000048 schema and role grants."
assert_schema_and_privileges

echo "Creating an unrelated business-data probe before rolling back 000048."
run_psql "$MIGRATIONS_DATABASE_URL" -v ON_ERROR_STOP=1 \
  -c "CREATE TABLE IF NOT EXISTS public.migration_business_data_probe (id INTEGER PRIMARY KEY, marker TEXT NOT NULL)" \
  -c "INSERT INTO public.migration_business_data_probe(id, marker) VALUES (1, 'survives-000048') ON CONFLICT (id) DO UPDATE SET marker = EXCLUDED.marker"

echo "Rolling migration 000048 back on the disposable PostgreSQL database."
run_migrate down 1
version_after_down="$(run_psql "$TEST_DATABASE_URL" -v ON_ERROR_STOP=1 -Atc \
  "SELECT version::text || ':' || dirty::text FROM public.schema_migrations")"
if [ "$version_after_down" != "47:false" ]; then
  echo "ERROR: expected clean migration state 47:false after rollback, got $version_after_down"
  exit 1
fi
business_probe_after_down="$(run_psql "$MIGRATIONS_DATABASE_URL" -Atc \
  "SELECT marker FROM public.migration_business_data_probe WHERE id = 1")"
if [ "$business_probe_after_down" != "survives-000048" ]; then
  echo "ERROR: migration 000048 rollback changed unrelated business data: $business_probe_after_down"
  exit 1
fi

remaining_tables="$(run_psql "$TEST_DATABASE_URL" -v ON_ERROR_STOP=1 -Atc \
  "SELECT count(*) FROM pg_class
   WHERE relnamespace = 'public'::regnamespace
     AND relkind = 'r'
     AND relname IN (
       'platform_event_aggregate_sequences',
       'platform_event_outbox',
       'platform_event_outbox_targets',
       'platform_event_deliveries',
       'platform_event_inbox'
     )")"
if [ "$remaining_tables" != "0" ]; then
  echo "ERROR: rollback left $remaining_tables platform event table(s)"
  exit 1
fi

echo "Re-applying migration 000048."
run_migrate goto 48
version_after_reapply="$(run_psql "$TEST_DATABASE_URL" -v ON_ERROR_STOP=1 -Atc \
  "SELECT version::text || ':' || dirty::text FROM public.schema_migrations")"
if [ "$version_after_reapply" != "48:false" ]; then
  echo "ERROR: expected clean migration version 48 after re-apply, got $version_after_reapply"
  exit 1
fi
assert_schema_and_privileges
business_probe_after_reapply="$(run_psql "$MIGRATIONS_DATABASE_URL" -Atc \
  "SELECT marker FROM public.migration_business_data_probe WHERE id = 1")"
if [ "$business_probe_after_reapply" != "survives-000048" ]; then
  echo "ERROR: migration 000048 re-apply changed unrelated business data: $business_probe_after_reapply"
  exit 1
fi

echo "Platform Eventing migration 000048 apply, privilege, rollback, business-data preservation and re-apply checks passed."
