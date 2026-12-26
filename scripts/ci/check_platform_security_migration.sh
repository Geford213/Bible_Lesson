#!/usr/bin/env bash
set -euo pipefail

: "$CI_POSTGRES_IMAGE"
: "$CI_MIGRATE_IMAGE"
: "$TEST_DATABASE_URL"
: "$MIGRATIONS_DATABASE_URL"
: "$RUNTIME_DATABASE_URL"
: "$STAFF_DATABASE_URL"
: "$WORKER_DATABASE_URL"
: "$RLS_CONTEXT_KEY_ID"
: "$RLS_CONTEXT_SIGNING_KEY_HEX"
: "$GITHUB_WORKSPACE"

run_psql() {
  local database_url="$1"
  shift
  docker run --rm --network host "$CI_POSTGRES_IMAGE" \
    psql "$database_url" -X -v ON_ERROR_STOP=1 "$@"
}

run_migrate() {
  docker run --rm --network host \
    -v "$GITHUB_WORKSPACE/backend/db/migrations:/migrations:ro" \
    "$CI_MIGRATE_IMAGE" \
    -path=/migrations \
    -database "$MIGRATIONS_DATABASE_URL" \
    "$@"
}

assert_ledger() {
  local expected="$1"
  local actual
  actual="$(run_psql "$MIGRATIONS_DATABASE_URL" -Atc \
    "SELECT version::text || ':' || dirty::text FROM public.schema_migrations")"
  if [ "$actual" != "$expected" ]; then
    echo "ERROR: expected clean migration ledger $expected, got $actual"
    exit 1
  fi
  echo "PASS: migration ledger $actual"
}

seed_verification_key() {
  docker run --rm --network host \
    -v "$GITHUB_WORKSPACE/backend/db/bootstrap:/bootstrap:ro" \
    -e RLS_CONTEXT_KEY_ID="$RLS_CONTEXT_KEY_ID" \
    -e RLS_CONTEXT_SIGNING_KEY_HEX="$RLS_CONTEXT_SIGNING_KEY_HEX" \
    "$CI_POSTGRES_IMAGE" \
    psql "$MIGRATIONS_DATABASE_URL" -X -v ON_ERROR_STOP=1 \
      -f /bootstrap/002_rls_context_keys.sql
}

run_context_test() {
  local database_url="$1"
  local actor_type="$2"
  local scope="$3"
  local expect_valid="$4"
  local expect_student="$5"
  docker run --rm --network host \
    -v "$GITHUB_WORKSPACE/backend/db/bootstrap/tests:/tests:ro" \
    -e RLS_CONTEXT_SIGNING_KEY_HEX="$RLS_CONTEXT_SIGNING_KEY_HEX" \
    "$CI_POSTGRES_IMAGE" \
    psql "$database_url" -X -v ON_ERROR_STOP=1 \
      --set=key_id="$RLS_CONTEXT_KEY_ID" \
      --set=actor_id=42 \
      --set=actor_type="$actor_type" \
      --set=scope="$scope" \
      --set=expect_valid="$expect_valid" \
      --set=expect_student="$expect_student" \
      --file=/tests/rls_context_regression.sql
}

verify_signed_rls_matrix() {
  echo "Verifying signed RLS context behavior for runtime, staff and worker logins."
  run_context_test "$RUNTIME_DATABASE_URL" student student:self true true
  run_context_test "$STAFF_DATABASE_URL" staff staff:admin true false
  run_context_test "$WORKER_DATABASE_URL" worker worker:delivery true false

  # A valid signature is insufficient when the claims do not match session_user.
  run_context_test "$RUNTIME_DATABASE_URL" staff staff:admin false false
  run_context_test "$STAFF_DATABASE_URL" worker worker:delivery false false
  run_context_test "$WORKER_DATABASE_URL" student student:self false false
}

policy_snapshot() {
  run_psql "$MIGRATIONS_DATABASE_URL" -Atc "
    SELECT
      count(*)::text || ':' ||
      md5(COALESCE(string_agg(
        concat_ws('|',
          namespace.nspname,
          relation.relname,
          policy.polname,
          policy.polcmd,
          policy.polpermissive::text,
          policy.polroles::text,
          COALESCE(pg_catalog.pg_get_expr(policy.polqual, policy.polrelid), ''),
          COALESCE(pg_catalog.pg_get_expr(policy.polwithcheck, policy.polrelid), '')
        ),
        E'\\n' ORDER BY namespace.nspname, relation.relname, policy.polname
      ), ''))
    FROM pg_catalog.pg_policy AS policy
    JOIN pg_catalog.pg_class AS relation ON relation.oid = policy.polrelid
    JOIN pg_catalog.pg_namespace AS namespace ON namespace.oid = relation.relnamespace
  "
}

echo "Checking that this disposable database starts at migration 48."
assert_ledger "48:false"

# The same unrelated row is carried through the 48 and 49 rollback/re-apply path.
business_probe="$(run_psql "$MIGRATIONS_DATABASE_URL" -Atc \
  "SELECT marker FROM public.migration_business_data_probe WHERE id = 1")"
if [ "$business_probe" != "survives-000048" ]; then
  echo "ERROR: the 000048 business-data preservation probe is missing or changed: $business_probe"
  exit 1
fi

# Key seeding must be rejected before 000049 is clean.
seed_error="$(docker run --rm --network host \
  -v "$GITHUB_WORKSPACE/backend/db/bootstrap:/bootstrap:ro" \
  -e RLS_CONTEXT_KEY_ID="$RLS_CONTEXT_KEY_ID" \
  -e RLS_CONTEXT_SIGNING_KEY_HEX="$RLS_CONTEXT_SIGNING_KEY_HEX" \
  "$CI_POSTGRES_IMAGE" \
  psql "$MIGRATIONS_DATABASE_URL" -X -v ON_ERROR_STOP=1 \
    -f /bootstrap/002_rls_context_keys.sql 2>&1)" && {
  echo "ERROR: RLS verification key seeding succeeded before migration 000049."
  exit 1
}
if ! grep -Fq "migration 000049_signed_rls_context must be clean before key seeding" <<< "$seed_error"; then
  echo "ERROR: key seeding failed for an unexpected reason."
  echo "$seed_error"
  exit 1
fi
echo "PASS: signed RLS key seeding is blocked at migration 48."

policies_before="$(policy_snapshot)"

echo "Applying migration 000049."
run_migrate up
assert_ledger "49:false"

echo "Seeding the signed RLS verification key."
seed_verification_key
seed_verification_key

run_psql "$MIGRATIONS_DATABASE_URL" -v ON_ERROR_STOP=1 <<'SQL'
DO $$
BEGIN
  IF NOT (
    NOT (SELECT rolsuper OR rolbypassrls FROM pg_catalog.pg_roles WHERE rolname = 'bible_runtime')
    AND NOT (SELECT rolsuper OR rolbypassrls FROM pg_catalog.pg_roles WHERE rolname = 'bible_staff')
    AND NOT (SELECT rolsuper OR rolbypassrls FROM pg_catalog.pg_roles WHERE rolname = 'bible_worker')
    AND NOT (SELECT rolsuper OR rolbypassrls FROM pg_catalog.pg_roles WHERE rolname = 'bible_migrator')
    AND (SELECT rolbypassrls AND NOT rolsuper FROM pg_catalog.pg_roles WHERE rolname = 'bible_system')
    AND pg_catalog.pg_has_role('bible_system', 'bible_runtime', 'MEMBER')
    AND NOT pg_catalog.pg_has_role('bible_runtime', 'bible_system', 'MEMBER')
    AND NOT pg_catalog.pg_has_role('bible_staff', 'bible_system', 'MEMBER')
    AND NOT pg_catalog.pg_has_role('bible_worker', 'bible_system', 'MEMBER')
    AND NOT pg_catalog.has_table_privilege('bible_runtime', 'public.schema_migrations', 'SELECT')
    AND NOT pg_catalog.has_table_privilege('bible_system', 'public.schema_migrations', 'SELECT')
  ) THEN
    RAISE EXCEPTION 'database role attributes, compatibility membership or migration-ledger privileges regressed';
  END IF;
END
$$;
SQL
echo "PASS: runtime/staff/worker/migrator are NOBYPASSRLS; system remains compatibility-only."

run_psql "$MIGRATIONS_DATABASE_URL" -v ON_ERROR_STOP=1 <<'SQL'
DO $$
BEGIN
  IF NOT (
    pg_catalog.to_regnamespace('rls_private') IS NOT NULL
    AND pg_catalog.to_regprocedure('public.app_rls_context_is_valid()') IS NOT NULL
    AND pg_catalog.to_regprocedure('public.app_rls_context_actor_id()') IS NOT NULL
    AND pg_catalog.to_regprocedure('public.app_rls_context_actor_type()') IS NOT NULL
    AND pg_catalog.to_regprocedure('public.app_rls_context_scope()') IS NOT NULL
    AND pg_catalog.to_regprocedure('public.app_rls_context_allows_student(bigint)') IS NOT NULL
    AND (SELECT count(*) = 1 FROM rls_private.rls_context_signing_keys WHERE key_id = 'ci-primary-2026')
    AND (SELECT count(*) = 5 FROM pg_catalog.pg_class c
         JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
         WHERE n.nspname = 'public' AND c.relkind = 'r'
           AND c.relname IN ('platform_event_aggregate_sequences','platform_event_outbox',
                             'platform_event_outbox_targets','platform_event_deliveries','platform_event_inbox'))
    AND EXISTS (SELECT 1 FROM pg_catalog.pg_extension
                WHERE extname = 'pgcrypto' AND extnamespace = 'public'::regnamespace)
  ) THEN
    RAISE EXCEPTION 'migration 000049 helper, key, extension or Eventing state is incomplete';
  END IF;
END
$$;
SQL
if [ "$(policy_snapshot)" != "$policies_before" ]; then
  echo "ERROR: applying migration 000049 changed existing RLS policies."
  exit 1
fi

verify_signed_rls_matrix

echo "Rolling migration 000049 back to migration 48."
run_migrate down 1
assert_ledger "48:false"

run_psql "$MIGRATIONS_DATABASE_URL" -v ON_ERROR_STOP=1 <<'SQL'
DO $$
BEGIN
  IF NOT (
    pg_catalog.to_regnamespace('rls_private') IS NULL
    AND pg_catalog.to_regprocedure('public.app_rls_context_is_valid()') IS NULL
    AND pg_catalog.to_regprocedure('public.app_rls_context_actor_id()') IS NULL
    AND pg_catalog.to_regprocedure('public.app_rls_context_actor_type()') IS NULL
    AND pg_catalog.to_regprocedure('public.app_rls_context_scope()') IS NULL
    AND pg_catalog.to_regprocedure('public.app_rls_context_allows_student(bigint)') IS NULL
    AND (SELECT count(*) = 5 FROM pg_catalog.pg_class c
         JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
         WHERE n.nspname = 'public' AND c.relkind = 'r'
           AND c.relname IN ('platform_event_aggregate_sequences','platform_event_outbox',
                             'platform_event_outbox_targets','platform_event_deliveries','platform_event_inbox'))
    AND EXISTS (SELECT 1 FROM pg_catalog.pg_extension
                WHERE extname = 'pgcrypto' AND extnamespace = 'public'::regnamespace)
    AND (SELECT marker = 'survives-000048'
         FROM public.migration_business_data_probe WHERE id = 1)
  ) THEN
    RAISE EXCEPTION 'migration 000049 rollback removed Eventing, pgcrypto or unrelated business data';
  END IF;
END
$$;
SQL
if [ "$(policy_snapshot)" != "$policies_before" ]; then
  echo "ERROR: rolling back migration 000049 changed existing RLS policies."
  exit 1
fi

echo "Re-applying migration 000049 and repeating key seeding."
run_migrate up
assert_ledger "49:false"
seed_verification_key
seed_verification_key

run_psql "$MIGRATIONS_DATABASE_URL" -v ON_ERROR_STOP=1 <<'SQL'
DO $$
BEGIN
  IF NOT (
    pg_catalog.to_regnamespace('rls_private') IS NOT NULL
    AND pg_catalog.to_regprocedure('public.app_rls_context_is_valid()') IS NOT NULL
    AND pg_catalog.to_regprocedure('public.app_rls_context_allows_student(bigint)') IS NOT NULL
    AND (SELECT count(*) = 1 FROM rls_private.rls_context_signing_keys WHERE key_id = 'ci-primary-2026')
    AND (SELECT marker = 'survives-000048'
         FROM public.migration_business_data_probe WHERE id = 1)
  ) THEN
    RAISE EXCEPTION 'migration 000049 re-apply or repeated key seed failed';
  END IF;
END
$$;
SQL
if [ "$(policy_snapshot)" != "$policies_before" ]; then
  echo "ERROR: re-applying migration 000049 changed existing RLS policies."
  exit 1
fi

verify_signed_rls_matrix

echo "Running the final migration upgrade to the repository's latest schema."
run_migrate up
assert_ledger "49:false"

echo "PASS: disposable PostgreSQL migration chain 000047 -> 000048 -> 000049, both rollback/re-apply paths, repeated key seeding, signed RLS matrix and business-data preservation."
