ALTER TABLE staff_referral_codes
    DROP CONSTRAINT staff_referral_codes_code_format_check;

-- The previous c_<staff_id> format was enumerable. Rotate every existing code
-- to an unguessable value before accepting the new 256-bit application format.
-- Two independent UUIDv4 values contribute 244 random bits on PostgreSQL 13+.
UPDATE staff_referral_codes
SET code = 'c_'
    || replace(gen_random_uuid()::TEXT, '-', '')
    || replace(gen_random_uuid()::TEXT, '-', '');

ALTER TABLE staff_referral_codes
    ADD CONSTRAINT staff_referral_codes_code_format_check
    CHECK (code ~ '^c_[0-9a-f]{64}$');
