-- Run only as the original PostgreSQL bootstrap superuser.
-- The script is idempotent and preserves application rows.
\set ON_ERROR_STOP on

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_roles
        WHERE rolname = session_user
          AND rolsuper
    ) THEN
        RAISE EXCEPTION 'role provisioning must be run by the PostgreSQL bootstrap superuser';
    END IF;

    IF session_user IN ('bible_runtime', 'bible_migrator') THEN
        RAISE EXCEPTION 'POSTGRES_USER must remain the original administrative role, not an application role';
    END IF;
END
$$;

SELECT format(
    'CREATE ROLE bible_runtime LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS PASSWORD %L',
    :'runtime_password'
)
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'bible_runtime');
\gexec

ALTER ROLE bible_runtime
    WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS
    PASSWORD :'runtime_password';

-- Keep a pre-existing bible_system login completely untouched. This legacy
-- compatibility account is still BYPASSRLS by design until the later
-- integration cutover; do not rotate its password or change memberships.
SELECT NOT EXISTS (
    SELECT 1 FROM pg_roles WHERE rolname = 'bible_system'
) AS create_system_role
\gset

SELECT format(
    'CREATE ROLE bible_system LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE INHERIT NOREPLICATION BYPASSRLS PASSWORD %L',
    :'system_password'
)
WHERE :'create_system_role'::BOOLEAN
\gexec

-- Only a newly-created compatibility role receives the historical membership.
\if :create_system_role
GRANT bible_runtime TO bible_system;
SELECT format('GRANT CONNECT ON DATABASE %I TO bible_system', current_database())
\gexec
\endif

SELECT format(
    'CREATE ROLE bible_migrator LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS PASSWORD %L',
    :'migrations_password'
)
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'bible_migrator');
\gexec

ALTER ROLE bible_migrator
    WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS
    PASSWORD :'migrations_password';

-- Separate authenticated sessions for staff APIs and background workers.
-- Neither role inherits application privileges or bypasses row-level security.
SELECT format(
    'CREATE ROLE bible_staff LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS PASSWORD %L',
    :'staff_password'
)
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'bible_staff');
\gexec

ALTER ROLE bible_staff
    WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS
    PASSWORD :'staff_password';

SELECT format(
    'CREATE ROLE bible_worker LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS PASSWORD %L',
    :'worker_password'
)
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'bible_worker');
\gexec

ALTER ROLE bible_worker
    WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS
    PASSWORD :'worker_password';

-- NOINHERIT blocks automatic privilege inheritance, but a membership could
-- still permit SET ROLE. Refuse ambiguous pre-existing memberships instead.
DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM pg_catalog.pg_auth_members membership
        WHERE membership.member IN (
            (SELECT oid FROM pg_catalog.pg_roles WHERE rolname = 'bible_staff'),
            (SELECT oid FROM pg_catalog.pg_roles WHERE rolname = 'bible_worker')
        )
    ) THEN
        RAISE EXCEPTION 'bible_staff and bible_worker must not inherit membership in any other role';
    END IF;
END
$$;

-- Snapshot effective privileges first: REVOKE FROM PUBLIC must not silently
-- remove database access the pre-existing bible_system login relied on.
SELECT
    has_database_privilege('bible_system', current_database(), 'CONNECT') AS system_db_connect,
    has_database_privilege('bible_system', current_database(), 'CREATE') AS system_db_create,
    has_database_privilege('bible_system', current_database(), 'TEMP') AS system_db_temp
\gset

SELECT format(
    'REVOKE ALL PRIVILEGES ON DATABASE %I FROM PUBLIC',
    current_database()
)
\gexec

\if :system_db_connect
SELECT format('GRANT CONNECT ON DATABASE %I TO bible_system', current_database())
\gexec
\endif
\if :system_db_create
SELECT format('GRANT CREATE ON DATABASE %I TO bible_system', current_database())
\gexec
\endif
\if :system_db_temp
SELECT format('GRANT TEMPORARY ON DATABASE %I TO bible_system', current_database())
\gexec
\endif

SELECT format(
    'GRANT CONNECT ON DATABASE %I TO bible_runtime, bible_migrator, bible_staff, bible_worker',
    current_database()
)
\gexec

-- The migration role owns only this application database and its schema objects.
SELECT format(
    'ALTER DATABASE %I OWNER TO bible_migrator',
    current_database()
)
\gexec

-- Transfer only application objects in public; leave PostgreSQL system objects untouched.
ALTER SCHEMA public OWNER TO bible_migrator;

SELECT format(
    'ALTER %s %I.%I OWNER TO bible_migrator',
    CASE c.relkind
        WHEN 'r' THEN 'TABLE'
        WHEN 'p' THEN 'TABLE'
        WHEN 'v' THEN 'VIEW'
        WHEN 'm' THEN 'MATERIALIZED VIEW'
        WHEN 'f' THEN 'FOREIGN TABLE'
        WHEN 'S' THEN 'SEQUENCE'
    END,
    n.nspname,
    c.relname
)
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = 'public'
  -- Legacy objects may have been created by bible_app, bible_runtime, postgres,
  -- or another historical role. Normalize every non-extension application
  -- relation in public, not only objects owned by the current bootstrap role.
  AND c.relowner <> (SELECT oid FROM pg_roles WHERE rolname = 'bible_migrator')
  AND c.relkind IN ('r', 'p', 'v', 'm', 'f', 'S')
  AND NOT EXISTS (
      SELECT 1
      FROM pg_depend d
      WHERE d.classid = 'pg_class'::regclass
        AND d.objid = c.oid
        AND d.refclassid = 'pg_extension'::regclass
        AND d.deptype = 'e'
  )
  -- Serial/identity sequences are owned by their table. PostgreSQL transfers
  -- them automatically when the table owner changes, so do not ALTER them alone.
  AND NOT (
      c.relkind = 'S'
      AND EXISTS (
          SELECT 1
          FROM pg_depend d
          WHERE d.classid = 'pg_class'::regclass
            AND d.objid = c.oid
            AND d.refclassid = 'pg_class'::regclass
            AND d.deptype IN ('a', 'i')
      )
  )
ORDER BY CASE c.relkind WHEN 'v' THEN 1 WHEN 'm' THEN 2 ELSE 0 END
\gexec

-- golang-migrate may have created this ledger under an earlier owner.
-- Transfer it explicitly and retain its migration-role ownership.
DO $$
BEGIN
    IF to_regclass('public.schema_migrations') IS NOT NULL THEN
        EXECUTE 'ALTER TABLE public.schema_migrations OWNER TO bible_migrator';
        EXECUTE 'GRANT ALL PRIVILEGES ON TABLE public.schema_migrations TO bible_migrator';
    END IF;
END
$$;

SELECT format(
    'ALTER %s %I.%I OWNER TO bible_migrator',
    CASE t.typtype WHEN 'd' THEN 'DOMAIN' ELSE 'TYPE' END,
    n.nspname,
    t.typname
)
FROM pg_type t
JOIN pg_namespace n ON n.oid = t.typnamespace
WHERE n.nspname = 'public'
  AND t.typowner <> (SELECT oid FROM pg_roles WHERE rolname = 'bible_migrator')
  AND t.typtype IN ('d', 'e', 'r', 'm')
  AND NOT EXISTS (
      SELECT 1
      FROM pg_depend d
      WHERE d.classid = 'pg_type'::regclass
        AND d.objid = t.oid
        AND d.refclassid = 'pg_extension'::regclass
        AND d.deptype = 'e'
  )
\gexec

SELECT format(
    'ALTER %s %I.%I(%s) OWNER TO bible_migrator',
    CASE p.prokind
        WHEN 'p' THEN 'PROCEDURE'
        WHEN 'a' THEN 'AGGREGATE'
        ELSE 'FUNCTION'
    END,
    n.nspname,
    p.proname,
    pg_get_function_identity_arguments(p.oid)
)
FROM pg_proc p
JOIN pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname = 'public'
  AND p.proowner <> (SELECT oid FROM pg_roles WHERE rolname = 'bible_migrator')
  AND p.prokind IN ('f', 'p', 'a', 'w')
  AND NOT EXISTS (
      SELECT 1
      FROM pg_depend d
      WHERE d.classid = 'pg_proc'::regclass
        AND d.objid = p.oid
        AND d.refclassid = 'pg_extension'::regclass
        AND d.deptype = 'e'
  )
\gexec

-- Keep the migration ledger outside the runtime role's default ACL.
-- Clear both global and public-schema defaults left by earlier bootstraps
-- before creating the ledger, otherwise a fresh ledger would inherit them.
SET ROLE bible_migrator;
ALTER DEFAULT PRIVILEGES
    REVOKE ALL PRIVILEGES ON TABLES FROM bible_runtime;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
    REVOKE ALL PRIVILEGES ON TABLES FROM bible_runtime;
ALTER DEFAULT PRIVILEGES
    REVOKE ALL PRIVILEGES ON SEQUENCES FROM bible_runtime;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
    REVOKE ALL PRIVILEGES ON SEQUENCES FROM bible_runtime;

-- golang-migrate creates this table on first use. Creating the standard,
-- empty ledger now ensures it exists before application migrations run.
CREATE TABLE IF NOT EXISTS public.schema_migrations (
    version BIGINT NOT NULL PRIMARY KEY,
    dirty BOOLEAN NOT NULL
);
RESET ROLE;

REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO bible_runtime, bible_staff, bible_worker;
GRANT USAGE, CREATE ON SCHEMA public TO bible_migrator;

REVOKE ALL PRIVILEGES ON ALL TABLES IN SCHEMA public FROM PUBLIC;
REVOKE ALL PRIVILEGES ON ALL SEQUENCES IN SCHEMA public FROM PUBLIC;

GRANT SELECT, INSERT, UPDATE
    ON ALL TABLES IN SCHEMA public TO bible_runtime;
REVOKE SELECT
    ON ALL SEQUENCES IN SCHEMA public FROM bible_runtime;
GRANT USAGE
    ON ALL SEQUENCES IN SCHEMA public TO bible_runtime;

-- Existing application tables receive only the DML needed for routine work.
-- DELETE is granted explicitly by migration 000026 to the small set of tables
-- for which the application has a real delete operation.
-- The migration ledger is a service table and must remain inaccessible to runtime.
DO $$
DECLARE
    v_column_name TEXT;
    v_ledger_oid OID := to_regclass('public.schema_migrations');
BEGIN
    IF v_ledger_oid IS NULL THEN
        RAISE EXCEPTION 'public.schema_migrations must exist after bootstrap';
    END IF;

    EXECUTE 'REVOKE ALL PRIVILEGES ON TABLE public.schema_migrations FROM bible_runtime, PUBLIC CASCADE';

    -- Table-level REVOKE does not remove independent column-level grants.
    FOR v_column_name IN
        SELECT attname
        FROM pg_attribute
        WHERE attrelid = v_ledger_oid
          AND attnum > 0
          AND NOT attisdropped
    LOOP
        EXECUTE format(
            'REVOKE ALL PRIVILEGES (%I) ON TABLE public.schema_migrations FROM bible_runtime, PUBLIC CASCADE',
            v_column_name
        );
    END LOOP;

    IF pg_get_userbyid((SELECT relowner FROM pg_class WHERE oid = v_ledger_oid))
       <> 'bible_migrator' THEN
        RAISE EXCEPTION 'bible_migrator must own public.schema_migrations';
    END IF;

    IF has_table_privilege('bible_runtime', v_ledger_oid, 'SELECT')
       OR has_table_privilege('bible_runtime', v_ledger_oid, 'INSERT')
       OR has_table_privilege('bible_runtime', v_ledger_oid, 'UPDATE')
       OR has_table_privilege('bible_runtime', v_ledger_oid, 'DELETE')
       OR has_table_privilege('bible_runtime', v_ledger_oid, 'TRUNCATE')
       OR has_table_privilege('bible_runtime', v_ledger_oid, 'REFERENCES')
       OR has_table_privilege('bible_runtime', v_ledger_oid, 'TRIGGER')
       OR has_table_privilege('bible_runtime', v_ledger_oid, 'MAINTAIN')
       OR has_any_column_privilege('bible_runtime', v_ledger_oid, 'SELECT')
       OR has_any_column_privilege('bible_runtime', v_ledger_oid, 'INSERT')
       OR has_any_column_privilege('bible_runtime', v_ledger_oid, 'UPDATE')
       OR has_any_column_privilege('bible_runtime', v_ledger_oid, 'REFERENCES') THEN
        RAISE EXCEPTION 'bible_runtime must not have any privilege on public.schema_migrations';
    END IF;
END
$$;

SELECT format(
    'GRANT USAGE ON TYPE %I.%I TO bible_runtime',
    n.nspname,
    t.typname
)
FROM pg_type t
JOIN pg_namespace n ON n.oid = t.typnamespace
WHERE n.nspname = 'public'
  AND t.typtype IN ('d', 'e', 'r', 'm')
\gexec

-- Fail closed for future migrations: new tables and sequences receive no
-- runtime DML privileges unless that migration explicitly grants them.
SET ROLE bible_migrator;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
    REVOKE ALL ON TABLES FROM PUBLIC;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
    REVOKE ALL ON SEQUENCES FROM PUBLIC;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
    REVOKE ALL ON TABLES FROM bible_runtime;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
    REVOKE ALL ON SEQUENCES FROM bible_runtime;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
    GRANT USAGE ON TYPES TO bible_runtime;

-- The migration role, not the backend runtime role, must be able to read
-- the version ledger used by golang-migrate.
DO $$
BEGIN
    IF to_regclass('public.schema_migrations') IS NOT NULL THEN
        PERFORM 1 FROM public.schema_migrations LIMIT 1;
    END IF;
END
$$;
RESET ROLE;
