#!/bin/sh
set -eu
SECRET_ROOT=/run/tele-arch-db-secrets
read_secret() {
    file=$1
    [ -r "$file" ] || { printf '%s\n' 'PostgreSQL role bootstrap: required credential is unreadable' >&2; exit 1; }
    value=$(cat "$file") || { printf '%s\n' 'PostgreSQL role bootstrap: cannot read credential' >&2; exit 1; }
    case "$value" in ''|*[!0-9a-f]*) printf '%s\n' 'PostgreSQL role bootstrap: invalid credential format' >&2; exit 1;; esac
    [ "${#value}" -eq 64 ] || { printf '%s\n' 'PostgreSQL role bootstrap: invalid credential length' >&2; exit 1; }
    printf '%s' "$value"
}
AUTH_PW=$(read_secret "$SECRET_ROOT/auth/auth_runtime_password")
USER_PW=$(read_secret "$SECRET_ROOT/user/DATABASE_PASSWORD")
LESSONS_PW=$(read_secret "$SECRET_ROOT/lessons/lessons_runtime_password")
LESSONS_SYS_PW=$(read_secret "$SECRET_ROOT/lessons/lessons_system_password")
MIGRATOR_PW=$(read_secret "$SECRET_ROOT/migrator/tele_arch_migrator_password")
PLATFORM_KEY_PW=$(read_secret "$SECRET_ROOT/platform/platform_key_provisioner_password")
PLATFORM_AUDIT_PW=$(read_secret "$SECRET_ROOT/platform/platform_audit_ingestor_password")
psql --no-psqlrc --set ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<SQL
DO \$bootstrap\$
DECLARE
    role_name text;
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'auth_runtime') THEN
        EXECUTE format('CREATE ROLE auth_runtime LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD %L', '$AUTH_PW');
    ELSE
        EXECUTE format('ALTER ROLE auth_runtime LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD %L', '$AUTH_PW');
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'user_runtime') THEN
        EXECUTE format('CREATE ROLE user_runtime LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD %L', '$USER_PW');
    ELSE
        EXECUTE format('ALTER ROLE user_runtime LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD %L', '$USER_PW');
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'user_system') THEN
        EXECUTE 'CREATE ROLE user_system NOLOGIN NOSUPERUSER NOBYPASSRLS';
    ELSE
        EXECUTE 'ALTER ROLE user_system NOLOGIN NOSUPERUSER NOBYPASSRLS PASSWORD NULL';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'lessons_runtime') THEN
        EXECUTE format('CREATE ROLE lessons_runtime LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD %L', '$LESSONS_PW');
    ELSE
        EXECUTE format('ALTER ROLE lessons_runtime LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD %L', '$LESSONS_PW');
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'lessons_system') THEN
        EXECUTE format('CREATE ROLE lessons_system LOGIN NOSUPERUSER BYPASSRLS PASSWORD %L', '$LESSONS_SYS_PW');
    ELSE
        EXECUTE format('ALTER ROLE lessons_system LOGIN NOSUPERUSER BYPASSRLS PASSWORD %L', '$LESSONS_SYS_PW');
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'tele_arch_migrator') THEN
        EXECUTE format('CREATE ROLE tele_arch_migrator LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD %L', '$MIGRATOR_PW');
    ELSE
        EXECUTE format('ALTER ROLE tele_arch_migrator LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD %L', '$MIGRATOR_PW');
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'platform_key_provisioner') THEN
        EXECUTE format('CREATE ROLE platform_key_provisioner LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD %L', '$PLATFORM_KEY_PW');
    ELSE
        EXECUTE format('ALTER ROLE platform_key_provisioner LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD %L', '$PLATFORM_KEY_PW');
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'platform_audit_ingestor') THEN
        EXECUTE format('CREATE ROLE platform_audit_ingestor LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD %L', '$PLATFORM_AUDIT_PW');
    ELSE
        EXECUTE format('ALTER ROLE platform_audit_ingestor LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD %L', '$PLATFORM_AUDIT_PW');
    END IF;

    -- C2 technical owner/verifier roles are created by bootstrap so the
    -- dedicated Migration Engine role never needs CREATEROLE or SUPERUSER.
    FOREACH role_name IN ARRAY ARRAY[
        'auth_owner', 'user_owner', 'lessons_owner', 'platform_owner',
        'platform_context_verifier', 'platform_audit_writer'
    ] LOOP
        IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = role_name) THEN
            EXECUTE format('CREATE ROLE %I NOLOGIN NOSUPERUSER NOBYPASSRLS', role_name);
        ELSE
            EXECUTE format('ALTER ROLE %I NOLOGIN NOSUPERUSER NOBYPASSRLS', role_name);
        END IF;
    END LOOP;
END
\$bootstrap\$;
REVOKE CONNECT ON DATABASE tele_arch FROM PUBLIC;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT CONNECT ON DATABASE tele_arch TO tele_arch_migrator;
GRANT CREATE ON DATABASE tele_arch TO tele_arch_migrator WITH GRANT OPTION;
GRANT auth_owner, user_owner, lessons_owner, platform_owner,
      platform_context_verifier, platform_audit_writer
TO tele_arch_migrator WITH ADMIN OPTION, INHERIT FALSE, SET TRUE;
GRANT USAGE, CREATE ON SCHEMA public TO tele_arch_migrator;
GRANT CONNECT ON DATABASE tele_arch TO auth_runtime, user_runtime, lessons_runtime, lessons_system, platform_key_provisioner, platform_audit_ingestor, tele_arch_migrator;
REVOKE CONNECT ON DATABASE tele_arch FROM user_system;
DO \$memberships\$
DECLARE
    role_name text;
BEGIN
    FOREACH role_name IN ARRAY ARRAY[
        'auth_owner', 'user_owner', 'lessons_owner', 'platform_owner',
        'platform_context_verifier', 'platform_audit_writer', 'tele_arch_migrator'
    ] LOOP
        IF EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = role_name) THEN
            EXECUTE format('REVOKE %I FROM user_system', role_name);
        END IF;
    END LOOP;
END
\$memberships\$;
SQL
unset AUTH_PW USER_PW LESSONS_PW LESSONS_SYS_PW MIGRATOR_PW PLATFORM_KEY_PW PLATFORM_AUDIT_PW
printf '%s\n' 'PostgreSQL application and Platform technical roles are provisioned.'
