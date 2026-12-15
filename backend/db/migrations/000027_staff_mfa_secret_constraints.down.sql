ALTER TABLE staff_mfa_challenges
    DROP CONSTRAINT IF EXISTS staff_mfa_enroll_secret_not_null_chk;

ALTER TABLE staff_accounts
    DROP CONSTRAINT IF EXISTS staff_accounts_mfa_secret_not_null_chk;
