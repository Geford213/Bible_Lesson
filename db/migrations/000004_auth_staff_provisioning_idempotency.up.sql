-- 000004: make Auth staff provisioning safe to retry after ambiguous responses.
-- The command stores hashes and a staff identity only; it never stores a
-- temporary password or any recoverable password material.
SET LOCAL ROLE auth_owner;

CREATE TABLE auth.staff_provisioning_commands (
    idempotency_key_hash bytea PRIMARY KEY,
    request_fingerprint bytea NOT NULL,
    actor_staff_id bigint NOT NULL
        REFERENCES auth.staff_auth_accounts(staff_id) ON DELETE RESTRICT,
    staff_id bigint NOT NULL UNIQUE
        REFERENCES auth.staff_auth_accounts(staff_id) ON DELETE RESTRICT,
    credential_hash_digest bytea NOT NULL,
    temporary_password_digest bytea NOT NULL,
    activation_completed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT staff_provisioning_key_hash_size
        CHECK (pg_catalog.octet_length(idempotency_key_hash) = 32),
    CONSTRAINT staff_provisioning_fingerprint_size
        CHECK (pg_catalog.octet_length(request_fingerprint) = 32),
    CONSTRAINT staff_provisioning_credential_digest_size
        CHECK (pg_catalog.octet_length(credential_hash_digest) = 32),
    CONSTRAINT staff_provisioning_temporary_password_digest_size
        CHECK (pg_catalog.octet_length(temporary_password_digest) = 32),
    CONSTRAINT staff_provisioning_actor_target_distinct
        CHECK (actor_staff_id <> staff_id)
);

CREATE INDEX staff_provisioning_commands_actor_created_idx
    ON auth.staff_provisioning_commands(actor_staff_id, created_at DESC);

REVOKE ALL ON auth.staff_provisioning_commands FROM PUBLIC, auth_runtime;
GRANT SELECT, INSERT, UPDATE ON auth.staff_provisioning_commands TO auth_runtime;

ALTER TABLE auth.staff_provisioning_commands OWNER TO auth_owner;

RESET ROLE;
