ALTER TABLE students
    DROP CONSTRAINT IF EXISTS students_course_mode_policy_chk;

ALTER TABLE students
    DROP COLUMN IF EXISTS course_mode_policy;

DROP INDEX IF EXISTS staff_referral_codes_curator_only_code_uq;

ALTER TABLE staff_referral_codes
    DROP CONSTRAINT IF EXISTS staff_referral_codes_curator_only_code_format_chk;

ALTER TABLE staff_referral_codes
    DROP COLUMN IF EXISTS curator_only_code;
