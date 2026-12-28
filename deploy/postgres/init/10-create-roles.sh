#!/bin/sh
set -eu
SECRET_ROOT=/run/tele-arch-db-secrets
read_secret() {
 f=$1
 [ -r "$f" ] || { printf '%s\n' 'PostgreSQL role bootstrap: required credential is unreadable' >&2; exit 1; }
 v=$(cat "$f") || { printf '%s\n' 'PostgreSQL role bootstrap: cannot read credential' >&2; exit 1; }
 case "$v" in ''|*[!0-9a-f]*) printf '%s\n' 'PostgreSQL role bootstrap: invalid credential format' >&2; exit 1;; esac
 [ "${#v}" -eq 64 ] || { printf '%s\n' 'PostgreSQL role bootstrap: invalid credential length' >&2; exit 1; }
 printf '%s' "$v"
}
AUTH_PW=$(read_secret "$SECRET_ROOT/auth/auth_runtime_password")
USER_PW=$(read_secret "$SECRET_ROOT/user/DATABASE_PASSWORD")
USER_SYS_PW=$(read_secret "$SECRET_ROOT/user/DATABASE_SYSTEM_PASSWORD")
LESSONS_PW=$(read_secret "$SECRET_ROOT/lessons/lessons_runtime_password")
LESSONS_SYS_PW=$(read_secret "$SECRET_ROOT/lessons/lessons_system_password")
MIGRATOR_PW=$(read_secret "$SECRET_ROOT/migrator/tele_arch_migrator_password")
psql --no-psqlrc --set ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<SQL
CREATE ROLE auth_runtime WITH LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD '$AUTH_PW';
CREATE ROLE user_runtime WITH LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD '$USER_PW';
CREATE ROLE user_system WITH LOGIN NOSUPERUSER BYPASSRLS PASSWORD '$USER_SYS_PW';
CREATE ROLE lessons_runtime WITH LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD '$LESSONS_PW';
CREATE ROLE lessons_system WITH LOGIN NOSUPERUSER BYPASSRLS PASSWORD '$LESSONS_SYS_PW';
CREATE ROLE tele_arch_migrator WITH LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD '$MIGRATOR_PW';

-- Keep application identities free of DDL privileges. The dedicated
-- migration identity owns its history table and schemas created by migrations.
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT CONNECT, CREATE ON DATABASE tele_arch TO tele_arch_migrator;
GRANT USAGE, CREATE ON SCHEMA public TO tele_arch_migrator;
SQL
unset AUTH_PW USER_PW USER_SYS_PW LESSONS_PW LESSONS_SYS_PW MIGRATOR_PW
printf '%s\n' 'PostgreSQL application roles created.'
