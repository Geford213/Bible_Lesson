DROP INDEX public.course_enrollments_student_course_latest_idx;

DROP INDEX public.answer_attempts_history_idx;
CREATE INDEX answer_attempts_history_idx
    ON public.answer_attempts (enrollment_id, question_id, created_at DESC);
