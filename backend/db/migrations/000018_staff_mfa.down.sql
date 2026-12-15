DROP TABLE IF EXISTS staff_mfa_recovery_codes;
DROP TABLE IF EXISTS staff_mfa_challenges;
ALTER TABLE staff_accounts
    DROP CONSTRAINT IF EXISTS staff_accounts_mfa_secret_chk,
    DROP COLUMN IF EXISTS mfa_challenge_last_issued_at,
    DROP COLUMN IF EXISTS mfa_last_counter,
    DROP COLUMN IF EXISTS mfa_secret_ciphertext,
    DROP COLUMN IF EXISTS mfa_enabled;
