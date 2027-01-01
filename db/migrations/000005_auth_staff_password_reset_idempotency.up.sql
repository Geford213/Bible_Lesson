SET LOCAL ROLE auth_owner;

-- Durable replay ledger for administrative password resets. It stores only
-- hashes/digests, never the temporary password or a recoverable credential.
CREATE TABLE auth.staff_password_reset_commands (
    idempotency_key_hash bytea PRIMARY KEY,
    request_fingerprint bytea NOT NULL,
    actor_staff_id bigint NOT NULL
        REFERENCES auth.staff_auth_accounts(staff_id) ON DELETE RESTRICT,
    target_staff_id bigint NOT NULL
        REFERENCES auth.staff_auth_accounts(staff_id) ON DELETE RESTRICT,
    credential_hash_digest bytea NOT NULL,
    temporary_password_digest bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT staff_password_reset_key_hash_size
        CHECK (pg_catalog.octet_length(idempotency_key_hash) = 32),
    CONSTRAINT staff_password_reset_fingerprint_size
        CHECK (pg_catalog.octet_length(request_fingerprint) = 32),
    CONSTRAINT staff_password_reset_credential_digest_size
        CHECK (pg_catalog.octet_length(credential_hash_digest) = 32),
    CONSTRAINT staff_password_reset_temporary_digest_size
        CHECK (pg_catalog.octet_length(temporary_password_digest) = 32),
    CONSTRAINT staff_password_reset_actor_target_distinct
        CHECK (actor_staff_id <> target_staff_id)
);

CREATE INDEX staff_password_reset_commands_target_created_idx
    ON auth.staff_password_reset_commands(target_staff_id, created_at DESC);

REVOKE ALL ON auth.staff_password_reset_commands FROM PUBLIC, auth_runtime;
GRANT SELECT, INSERT, UPDATE ON auth.staff_password_reset_commands TO auth_runtime;
ALTER TABLE auth.staff_password_reset_commands OWNER TO auth_owner;

RESET ROLE;
