ALTER TABLE staff_accounts
    DROP CONSTRAINT IF EXISTS staff_accounts_mfa_reset_metadata_chk,
    DROP COLUMN IF EXISTS mfa_last_reset_reason,
    DROP COLUMN IF EXISTS mfa_last_reset_by_staff_id,
    DROP COLUMN IF EXISTS mfa_last_reset_at;

ALTER TABLE staff_sessions
    DROP COLUMN IF EXISTS mfa_verified_at;
