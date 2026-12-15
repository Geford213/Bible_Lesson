DROP TABLE IF EXISTS staff_mfa_device_rotations;

ALTER TABLE staff_accounts
    DROP COLUMN IF EXISTS mfa_recovery_codes_rotated_at,
    DROP COLUMN IF EXISTS mfa_enabled_at;
