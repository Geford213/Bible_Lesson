ALTER TABLE staff_referral_codes
    DROP CONSTRAINT staff_referral_codes_code_format_check;

UPDATE staff_referral_codes
SET code = left(code, 64);

ALTER TABLE staff_referral_codes
    ADD CONSTRAINT staff_referral_codes_code_format_check
    CHECK (code ~ '^c_[0-9a-f]{62}$');
