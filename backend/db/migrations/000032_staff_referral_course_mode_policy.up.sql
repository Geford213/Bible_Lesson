-- Create separate Telegram invitations for mode choice and curator-only learning.
-- Existing staff referral owners retain their current choice link.
ALTER TABLE staff_referral_codes
    ADD COLUMN curator_only_code TEXT;

UPDATE staff_referral_codes
SET curator_only_code = 'k_' || left(
    replace(gen_random_uuid()::text || gen_random_uuid()::text, '-', ''),
    62
);

ALTER TABLE staff_referral_codes
    ALTER COLUMN curator_only_code SET NOT NULL;

ALTER TABLE staff_referral_codes
    ADD CONSTRAINT staff_referral_codes_curator_only_code_format_chk
    CHECK (curator_only_code ~ '^k_[0-9a-f]{62}$');

CREATE UNIQUE INDEX staff_referral_codes_curator_only_code_uq
    ON staff_referral_codes (curator_only_code);

-- This policy applies only to future course runs. Existing runs retain their
-- immutable ai/curator mode in course_enrollments.
ALTER TABLE students
    ADD COLUMN course_mode_policy TEXT NOT NULL DEFAULT 'choice';

ALTER TABLE students
    ADD CONSTRAINT students_course_mode_policy_chk
    CHECK (course_mode_policy IN ('choice', 'curator_only'));
