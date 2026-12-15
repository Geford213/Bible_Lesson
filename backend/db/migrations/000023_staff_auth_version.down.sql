DELETE FROM staff_mfa_challenges;

ALTER TABLE staff_mfa_challenges
    DROP COLUMN IF EXISTS auth_version;

ALTER TABLE staff_accounts
    DROP COLUMN IF EXISTS auth_version;
