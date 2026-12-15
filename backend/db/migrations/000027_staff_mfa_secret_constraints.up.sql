-- Close PostgreSQL CHECK's NULL-pass-through gap for enabled MFA records.
-- Do not silently disable MFA for an account whose encrypted seed is missing:
-- require the normal, audited administrator reset before applying this migration.
DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM staff_accounts
        WHERE mfa_enabled = TRUE
          AND (
              mfa_secret_ciphertext IS NULL
              OR octet_length(mfa_secret_ciphertext) < 48
          )
    ) THEN
        RAISE EXCEPTION
            'Cannot enforce staff MFA secret constraints: an enabled staff account has no valid encrypted TOTP secret. Perform an audited administrative MFA reset for the affected account(s), then retry the migration.';
    END IF;
END $$;

-- An enrollment challenge without a valid encrypted pending secret can never
-- complete successfully. Invalidate these short-lived, unusable challenges.
DELETE FROM staff_mfa_challenges
WHERE challenge_type = 'enroll'
  AND (
      pending_secret_ciphertext IS NULL
      OR octet_length(pending_secret_ciphertext) < 48
  );

ALTER TABLE staff_accounts
    ADD CONSTRAINT staff_accounts_mfa_secret_not_null_chk
    CHECK (
        mfa_enabled = FALSE
        OR (
            mfa_secret_ciphertext IS NOT NULL
            AND octet_length(mfa_secret_ciphertext) >= 48
        )
    );

ALTER TABLE staff_mfa_challenges
    ADD CONSTRAINT staff_mfa_enroll_secret_not_null_chk
    CHECK (
        challenge_type <> 'enroll'
        OR (
            pending_secret_ciphertext IS NOT NULL
            AND octet_length(pending_secret_ciphertext) >= 48
        )
    );
