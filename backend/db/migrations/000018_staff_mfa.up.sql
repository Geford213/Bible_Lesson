-- Mandatory staff MFA: encrypted TOTP seed, single-use challenges and recovery codes.
ALTER TABLE staff_accounts
    ADD COLUMN mfa_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN mfa_secret_ciphertext BYTEA,
    ADD COLUMN mfa_last_counter BIGINT NOT NULL DEFAULT -1,
    ADD COLUMN mfa_challenge_last_issued_at TIMESTAMPTZ,
    ADD CONSTRAINT staff_accounts_mfa_secret_chk CHECK (
        (mfa_enabled = FALSE AND mfa_secret_ciphertext IS NULL)
        OR
        (mfa_enabled = TRUE AND octet_length(mfa_secret_ciphertext) >= 48)
    );

CREATE TABLE staff_mfa_challenges (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    token_hash BYTEA NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    staff_id BIGINT NOT NULL REFERENCES staff_accounts(id) ON DELETE CASCADE,
    challenge_type TEXT NOT NULL CHECK (challenge_type IN ('login', 'enroll')),
    pending_secret_ciphertext BYTEA,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    attempts SMALLINT NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 5),
    consumed_at TIMESTAMPTZ,
    CHECK (expires_at > created_at),
    CHECK (
        (challenge_type = 'login' AND pending_secret_ciphertext IS NULL)
        OR
        (challenge_type = 'enroll' AND octet_length(pending_secret_ciphertext) >= 48)
    )
);

CREATE INDEX staff_mfa_challenges_expiry_idx
    ON staff_mfa_challenges (expires_at)
    WHERE consumed_at IS NULL;

CREATE TABLE staff_mfa_recovery_codes (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    staff_id BIGINT NOT NULL REFERENCES staff_accounts(id) ON DELETE CASCADE,
    code_hash BYTEA NOT NULL CHECK (octet_length(code_hash) = 32),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (staff_id, code_hash)
);

CREATE INDEX staff_mfa_recovery_codes_staff_idx
    ON staff_mfa_recovery_codes (staff_id);

-- Invalidate password-only sessions. All staff must complete MFA enrollment or verification.
UPDATE staff_sessions SET revoked_at = now() WHERE revoked_at IS NULL;
