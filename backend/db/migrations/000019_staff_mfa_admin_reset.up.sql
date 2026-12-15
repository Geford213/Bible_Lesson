-- Track that a staff session was issued only after a successful MFA enrollment or login.
-- Migration 000018 revoked every older password-only session, so any session
-- still active here was established through the mandatory MFA flow.
ALTER TABLE staff_sessions
    ADD COLUMN mfa_verified_at TIMESTAMPTZ;

UPDATE staff_sessions
SET mfa_verified_at = created_at
WHERE revoked_at IS NULL;

-- Record the most recent administrative or operator-assisted MFA reset.
ALTER TABLE staff_accounts
    ADD COLUMN mfa_last_reset_at TIMESTAMPTZ,
    ADD COLUMN mfa_last_reset_by_staff_id BIGINT
        REFERENCES staff_accounts(id) ON DELETE SET NULL,
    ADD COLUMN mfa_last_reset_reason TEXT,
    ADD CONSTRAINT staff_accounts_mfa_reset_metadata_chk CHECK (
        (mfa_last_reset_at IS NULL AND mfa_last_reset_reason IS NULL)
        OR
        (mfa_last_reset_at IS NOT NULL
            AND mfa_last_reset_reason IS NOT NULL
            AND length(btrim(mfa_last_reset_reason)) BETWEEN 10 AND 500)
    );
