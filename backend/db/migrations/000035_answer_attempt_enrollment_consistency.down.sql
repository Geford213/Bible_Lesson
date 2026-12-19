-- Remove only the enrollment-consistency guard introduced by 000035.
ALTER TABLE public.answer_attempts
    DROP CONSTRAINT IF EXISTS answer_attempts_answer_enrollment_fk;

ALTER TABLE public.student_answers
    DROP CONSTRAINT IF EXISTS student_answers_id_enrollment_uq;
