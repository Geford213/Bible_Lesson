-- Align the indexes used by the learner dashboard and answer-history queries
-- with their complete WHERE and ORDER BY clauses.
--
-- The dashboard selects the newest eligible run per student and course.
CREATE INDEX course_enrollments_student_course_latest_idx
    ON public.course_enrollments (student_id, course_id, run_number DESC, id DESC)
    WHERE status NOT IN ('cancelled', 'superseded');

-- Latest-attempt and history queries use id as a deterministic tie-breaker
-- when multiple attempts share the same created_at timestamp.
DROP INDEX public.answer_attempts_history_idx;
CREATE INDEX answer_attempts_history_idx
    ON public.answer_attempts (enrollment_id, question_id, created_at DESC, id DESC);
