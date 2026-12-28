#!/bin/sh
set -eu
umask 077
SECRETS_ROOT=${SECRETS_ROOT:-/secrets}
AUTH_DIR="$SECRETS_ROOT/auth"
USER_DIR="$SECRETS_ROOT/user"
LESSONS_DIR="$SECRETS_ROOT/lessons"
MIGRATOR_DIR="$SECRETS_ROOT/migrator"
POSTGRES_DIR="$SECRETS_ROOT/postgres"
fail() { printf '%s\n' "database secret initialization failed: $1" >&2; exit 1; }
prepare_dir() { dir=$1; mkdir -p "$dir"; [ -d "$dir" ] && [ ! -L "$dir" ] || fail "invalid secret directory"; chown 0:65532 "$dir"; chmod 0750 "$dir"; }
ensure_password() {
 file=$1; used_values=$2; value=''
 if [ -e "$file" ] || [ -L "$file" ]; then
  [ -f "$file" ] && [ ! -L "$file" ] || fail "invalid existing credential file"
  value=$(cat "$file") || fail "cannot read existing credential file"
  case "$value" in ''|*[!0-9a-f]*) fail "existing credential file is invalid";; esac
  [ "${#value}" -eq 64 ] || fail "existing credential length is invalid"
  case " $used_values " in *" $value "*) fail "existing credentials are not unique";; esac
 else
  while :; do
   value=$(openssl rand -hex 32) || fail "cryptographic random generation failed"
   case " $used_values " in *" $value "*) continue;; esac
   break
  done
  tmp="$file.tmp.$$"; (umask 077; printf '%s' "$value" > "$tmp") || fail "cannot write credential file"
  chown 0:65532 "$tmp"; chmod 0440 "$tmp"; mv "$tmp" "$file"
 fi
 chown 0:65532 "$file"; chmod 0440 "$file"; printf '%s' "$value"
}
write_file() {
 file=$1; expected=$2
 if [ -e "$file" ] || [ -L "$file" ]; then
  [ -f "$file" ] && [ ! -L "$file" ] || fail "invalid existing secret file"
  actual=$(cat "$file") || fail "cannot read existing secret file"
  [ "$actual" = "$expected" ] || fail "existing secret file mismatches stored credentials"
 else
  tmp="$file.tmp.$$"; (umask 077; printf '%s' "$expected" > "$tmp") || fail "cannot write secret file"
  chown 0:65532 "$tmp"; chmod 0440 "$tmp"; mv "$tmp" "$file"
 fi
 chown 0:65532 "$file"; chmod 0440 "$file"
}
for dir in "$AUTH_DIR" "$USER_DIR" "$LESSONS_DIR" "$MIGRATOR_DIR" "$POSTGRES_DIR"; do prepare_dir "$dir"; done
used=''
auth=$(ensure_password "$AUTH_DIR/auth_runtime_password" "$used"); used=$auth
user=$(ensure_password "$USER_DIR/DATABASE_PASSWORD" "$used"); used="$used $user"
user_system=$(ensure_password "$USER_DIR/DATABASE_SYSTEM_PASSWORD" "$used"); used="$used $user_system"
lessons=$(ensure_password "$LESSONS_DIR/lessons_runtime_password" "$used"); used="$used $lessons"
lessons_system=$(ensure_password "$LESSONS_DIR/lessons_system_password" "$used"); used="$used $lessons_system"
migrator=$(ensure_password "$MIGRATOR_DIR/tele_arch_migrator_password" "$used"); used="$used $migrator"
bootstrap=$(ensure_password "$POSTGRES_DIR/bootstrap_superuser_password" "$used")
write_file "$AUTH_DIR/AUTH_DATABASE_URL" "postgres://auth_runtime:$auth@postgres:5432/tele_arch?sslmode=disable"
write_file "$LESSONS_DIR/LESSONS_DATABASE_URL" "postgres://lessons_runtime:$lessons@postgres:5432/tele_arch?sslmode=disable"
write_file "$LESSONS_DIR/LESSONS_SYSTEM_DATABASE_URL" "postgres://lessons_system:$lessons_system@postgres:5432/tele_arch?sslmode=disable"
write_file "$MIGRATOR_DIR/TELE_ARCH_MIGRATOR_DATABASE_URL" "postgres://tele_arch_migrator:$migrator@postgres:5432/tele_arch?sslmode=disable"
for dir in "$AUTH_DIR" "$USER_DIR" "$LESSONS_DIR" "$MIGRATOR_DIR" "$POSTGRES_DIR"; do chmod 0550 "$dir"; done
printf '%s\n' 'PostgreSQL credential files are present and permissions are restricted.'
unset auth user user_system lessons lessons_system migrator bootstrap used
