-- This fixture runs after migration 000032 and before the new Referrals
-- override table is introduced. Migration 000046 must preserve this value.
UPDATE public.students
SET course_mode_policy = 'curator_only'
WHERE telegram_id = 880000000000001;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM public.students
        WHERE telegram_id = 880000000000001
          AND course_mode_policy = 'curator_only'
    ) THEN
        RAISE EXCEPTION 'course-mode migration fixture student was not found';
    END IF;
END;
$$;
