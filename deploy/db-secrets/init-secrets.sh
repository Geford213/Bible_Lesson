#!/bin/sh
set -eu
umask 077
SECRETS_ROOT=${SECRETS_ROOT:-/secrets}
AUTH_DIR="$SECRETS_ROOT/auth"
AUTH_CONTEXT_DIR="$SECRETS_ROOT/auth-context"
USER_DIR="$SECRETS_ROOT/user"
LESSONS_DIR="$SECRETS_ROOT/lessons"
MIGRATOR_DIR="$SECRETS_ROOT/migrator"
POSTGRES_DIR="$SECRETS_ROOT/postgres"
PLATFORM_DIR="$SECRETS_ROOT/platform"

fail() { printf '%s\n' "database secret initialization failed: $1" >&2; exit 1; }
prepare_dir() {
    dir=$1
    mkdir -p "$dir"
    [ -d "$dir" ] && [ ! -L "$dir" ] || fail "invalid secret directory"
    chown 0:65532 "$dir"
    chmod 0750 "$dir"
}

ensure_password() {
    file=$1
    used_values=$2
    value=''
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
        tmp="$file.tmp.$$"
        (umask 077; printf '%s' "$value" > "$tmp") || fail "cannot write credential file"
        chown 0:65532 "$tmp"
        chmod 0440 "$tmp"
        mv "$tmp" "$file"
    fi
    chown 0:65532 "$file"
    chmod 0440 "$file"
    printf '%s' "$value"
}

ensure_hex_secret() {
    file=$1
    hex_length=$2
    byte_length=$((hex_length / 2))
    value=''
    if [ -e "$file" ] || [ -L "$file" ]; then
        [ -f "$file" ] && [ ! -L "$file" ] || fail "invalid existing Platform secret file"
        # Existing Platform keys are mode 0400 and owned by UID 65532.
        # The initializer has CAP_CHOWN, so temporarily take ownership before
        # reading the key, then restore UID 65532 and mode 0400 below.
        chown 0:65532 "$file" || fail "cannot access existing Platform secret file"
        value=$(cat "$file") || fail "cannot read existing Platform secret file"
        case "$value" in ''|*[!0-9a-f]*) fail "existing Platform secret is invalid";; esac
        [ "${#value}" -eq "$hex_length" ] || fail "existing Platform secret has invalid length"
    else
        value=$(openssl rand -hex "$byte_length") || fail "cryptographic random generation failed"
        tmp="$file.tmp.$$"
        (umask 077; printf '%s' "$value" > "$tmp") || fail "cannot write Platform secret"
        chmod 0400 "$tmp"
        mv "$tmp" "$file"
    fi
    chmod 0400 "$file"
    chown 65532:65532 "$file"
    printf '%s' "$value"
}

ensure_base64_secret() {
    file=$1
    byte_length=$2
    value=''
    if [ -e "$file" ] || [ -L "$file" ]; then
        [ -f "$file" ] && [ ! -L "$file" ] || fail "invalid existing MFA encryption key file"
        value=$(cat "$file" | tr -d '\r\n') || fail "cannot read existing MFA encryption key"
        case "$value" in ''|*[!A-Za-z0-9+/=]*) fail "existing MFA encryption key is invalid";; esac
        [ "${#value}" -eq 44 ] || fail "existing MFA encryption key has invalid length"
        decoded_bytes=$(printf '%s' "$value" | openssl base64 -d -A 2>/dev/null | wc -c | tr -d '[:space:]')
        [ "$decoded_bytes" = "$byte_length" ] || fail "existing MFA encryption key does not decode to 32 bytes"
    else
        value=$(openssl rand -base64 "$byte_length" | tr -d '\r\n') || fail "cannot generate MFA encryption key"
        [ "${#value}" -eq 44 ] || fail "generated MFA encryption key has invalid length"
        tmp="$file.tmp.$"
        (umask 077; printf '%s' "$value" > "$tmp") || fail "cannot write MFA encryption key"
        chown 0:65532 "$tmp"
        chmod 0440 "$tmp"
        mv "$tmp" "$file"
    fi
    chown 0:65532 "$file"
    chmod 0440 "$file"
    printf '%s' "$value"
}

write_file() {
    file=$1
    expected=$2
    if [ -e "$file" ] || [ -L "$file" ]; then
        [ -f "$file" ] && [ ! -L "$file" ] || fail "invalid existing secret file"
        actual=$(cat "$file") || fail "cannot read existing secret file"
        [ "$actual" = "$expected" ] || fail "existing secret file mismatches stored credentials"
    else
        tmp="$file.tmp.$$"
        (umask 077; printf '%s' "$expected" > "$tmp") || fail "cannot write secret file"
        chown 0:65532 "$tmp"
        chmod 0440 "$tmp"
        mv "$tmp" "$file"
    fi
    chown 0:65532 "$file"
    chmod 0440 "$file"
}

for dir in "$AUTH_DIR" "$AUTH_CONTEXT_DIR" "$USER_DIR" "$LESSONS_DIR" "$MIGRATOR_DIR" "$POSTGRES_DIR" "$PLATFORM_DIR"; do
    prepare_dir "$dir"
done

used=''
auth=$(ensure_password "$AUTH_DIR/auth_runtime_password" "$used"); used=$auth
user=$(ensure_password "$USER_DIR/DATABASE_PASSWORD" "$used"); used="$used $user"
# User Service no longer has a system/BYPASSRLS database pool. Remove the
# credential from legacy secret volumes so it cannot be reused accidentally.
if [ -e "$USER_DIR/DATABASE_SYSTEM_PASSWORD" ] || [ -L "$USER_DIR/DATABASE_SYSTEM_PASSWORD" ]; then
    [ -f "$USER_DIR/DATABASE_SYSTEM_PASSWORD" ] && [ ! -L "$USER_DIR/DATABASE_SYSTEM_PASSWORD" ] || fail "invalid legacy User system credential file"
    rm -f "$USER_DIR/DATABASE_SYSTEM_PASSWORD" || fail "cannot remove retired User system credential"
fi
lessons=$(ensure_password "$LESSONS_DIR/lessons_runtime_password" "$used"); used="$used $lessons"
lessons_system=$(ensure_password "$LESSONS_DIR/lessons_system_password" "$used"); used="$used $lessons_system"
migrator=$(ensure_password "$MIGRATOR_DIR/tele_arch_migrator_password" "$used"); used="$used $migrator"
platform_key_password=$(ensure_password "$PLATFORM_DIR/platform_key_provisioner_password" "$used"); used="$used $platform_key_password"
platform_audit_password=$(ensure_password "$PLATFORM_DIR/platform_audit_ingestor_password" "$used"); used="$used $platform_audit_password"
bootstrap=$(ensure_password "$POSTGRES_DIR/bootstrap_superuser_password" "$used")

context_key=$(ensure_hex_secret "$PLATFORM_DIR/PLATFORM_CONTEXT_HMAC_KEY" 64)
context_key_id=$(ensure_hex_secret "$PLATFORM_DIR/PLATFORM_CONTEXT_KEY_ID" 16)
auth_actor_context_key=$(ensure_hex_secret "$AUTH_CONTEXT_DIR/AUTH_ACTOR_CONTEXT_HMAC_KEY" 64)
auth_actor_context_key_id=$(ensure_hex_secret "$AUTH_CONTEXT_DIR/AUTH_ACTOR_CONTEXT_KEY_ID" 16)
auth_mfa_encryption_key=$(ensure_base64_secret "$AUTH_DIR/AUTH_MFA_ENCRYPTION_KEY" 32)

write_file "$AUTH_DIR/AUTH_DATABASE_URL" "postgres://auth_runtime:$auth@postgres:5432/tele_arch?sslmode=disable"
write_file "$LESSONS_DIR/LESSONS_DATABASE_URL" "postgres://lessons_runtime:$lessons@postgres:5432/tele_arch?sslmode=disable"
write_file "$LESSONS_DIR/LESSONS_SYSTEM_DATABASE_URL" "postgres://lessons_system:$lessons_system@postgres:5432/tele_arch?sslmode=disable"
write_file "$MIGRATOR_DIR/TELE_ARCH_MIGRATOR_DATABASE_URL" "postgres://tele_arch_migrator:$migrator@postgres:5432/tele_arch?sslmode=disable"
write_file "$PLATFORM_DIR/PLATFORM_KEY_PROVISIONER_DATABASE_URL" "postgres://platform_key_provisioner:$platform_key_password@postgres:5432/tele_arch?sslmode=disable"
write_file "$PLATFORM_DIR/PLATFORM_AUDIT_INGESTOR_DATABASE_URL" "postgres://platform_audit_ingestor:$platform_audit_password@postgres:5432/tele_arch?sslmode=disable"

for dir in "$AUTH_DIR" "$AUTH_CONTEXT_DIR" "$USER_DIR" "$LESSONS_DIR" "$MIGRATOR_DIR" "$POSTGRES_DIR" "$PLATFORM_DIR"; do
    chmod 0550 "$dir"
done

printf '%s\n' 'PostgreSQL credentials and Platform context secrets are present with restricted permissions.'
unset auth user lessons lessons_system migrator platform_key_password platform_audit_password bootstrap used context_key context_key_id auth_actor_context_key auth_actor_context_key_id auth_mfa_encryption_key
