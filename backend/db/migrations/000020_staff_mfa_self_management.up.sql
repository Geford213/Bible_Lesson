ALTER TABLE staff_accounts
    ADD COLUMN mfa_enabled_at TIMESTAMPTZ,
    ADD COLUMN mfa_recovery_codes_rotated_at TIMESTAMPTZ;

-- The initial enrollment creates the first recovery-code set in the same
-- transaction as MFA activation. Use its oldest/newest creation timestamp to
-- populate useful history for staff who enrolled before this migration.
UPDATE staff_accounts account
SET mfa_enabled_at = COALESCE(
        (SELECT min(code.created_at)
         FROM staff_mfa_recovery_codes code
         WHERE code.staff_id = account.id),
        account.updated_at
    ),
    mfa_recovery_codes_rotated_at = (
        SELECT max(code.created_at)
        FROM staff_mfa_recovery_codes code
        WHERE code.staff_id = account.id
    )
WHERE account.mfa_enabled = TRUE;

CREATE TABLE staff_mfa_device_rotations (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    staff_id BIGINT NOT NULL REFERENCES staff_accounts(id) ON DELETE CASCADE,
    pending_secret_ciphertext BYTEA
        CHECK (pending_secret_ciphertext IS NULL OR octet_length(pending_secret_ciphertext) >= 48),
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'completed', 'cancelled', 'expired')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    attempts SMALLINT NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 5),
    finished_at TIMESTAMPTZ,
    CHECK (expires_at > created_at),
    CHECK (
        (status = 'pending' AND pending_secret_ciphertext IS NOT NULL AND finished_at IS NULL)
        OR
        (status <> 'pending' AND pending_secret_ciphertext IS NULL AND finished_at IS NOT NULL)
    )
);

CREATE UNIQUE INDEX staff_mfa_device_rotations_one_pending_uq
    ON staff_mfa_device_rotations (staff_id)
    WHERE status = 'pending';

CREATE INDEX staff_mfa_device_rotations_history_idx
    ON staff_mfa_device_rotations (staff_id, created_at DESC);
