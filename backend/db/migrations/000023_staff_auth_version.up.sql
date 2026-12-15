-- Bind each MFA challenge to the exact credential/account-state version
-- that was verified before the challenge was issued.
ALTER TABLE staff_accounts
    ADD COLUMN auth_version BIGINT NOT NULL DEFAULT 1
        CHECK (auth_version > 0);

-- Challenges issued before this migration have no trustworthy version proof.
-- Invalidate them instead of silently assigning them the initial version.
ALTER TABLE staff_mfa_challenges
    ADD COLUMN auth_version BIGINT NOT NULL DEFAULT 1
        CHECK (auth_version > 0);

DELETE FROM staff_mfa_challenges;
