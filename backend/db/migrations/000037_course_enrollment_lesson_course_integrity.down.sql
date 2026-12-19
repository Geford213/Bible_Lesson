DROP TRIGGER IF EXISTS course_enrollment_lessons_course_id_trg
    ON public.course_enrollment_lessons;
DROP FUNCTION IF EXISTS public.set_course_enrollment_lesson_course_id();

ALTER TABLE public.course_enrollment_lessons
    DROP CONSTRAINT IF EXISTS course_enrollment_lessons_course_lesson_fk,
    DROP CONSTRAINT IF EXISTS course_enrollment_lessons_course_enrollment_fk;

DROP INDEX IF EXISTS public.course_enrollment_lessons_course_lesson_idx;

ALTER TABLE public.course_enrollment_lessons
    DROP COLUMN IF EXISTS course_id;

ALTER TABLE public.course_enrollments
    DROP CONSTRAINT IF EXISTS course_enrollments_id_course_uq;
