-- Ensure every attempt references an answer from the same enrollment.
-- Lock both tables before the preflight check so concurrent writes cannot
-- introduce a mismatched pair between validation and constraint creation.
LOCK TABLE public.student_answers, public.answer_attempts
    IN SHARE ROW EXCLUSIVE MODE;

DO $$
DECLARE
    v_invalid_count BIGINT;
    v_examples TEXT;
BEGIN
    SELECT count(*)
    INTO v_invalid_count
    FROM public.answer_attempts AS attempt
    JOIN public.student_answers AS answer
      ON answer.id = attempt.answer_id
     AND answer.question_id = attempt.question_id
    WHERE answer.enrollment_id <> attempt.enrollment_id;

    IF v_invalid_count > 0 THEN
        SELECT string_agg(
            format(
                'attempt_id=%s answer_id=%s attempt_enrollment_id=%s answer_enrollment_id=%s',
                sample.attempt_id,
                sample.answer_id,
                sample.attempt_enrollment_id,
                sample.answer_enrollment_id
            ),
            '; ' ORDER BY sample.attempt_id
        )
        INTO v_examples
        FROM (
            SELECT
                attempt.id AS attempt_id,
                attempt.answer_id,
                attempt.enrollment_id AS attempt_enrollment_id,
                answer.enrollment_id AS answer_enrollment_id
            FROM public.answer_attempts AS attempt
            JOIN public.student_answers AS answer
              ON answer.id = attempt.answer_id
             AND answer.question_id = attempt.question_id
            WHERE answer.enrollment_id <> attempt.enrollment_id
            ORDER BY attempt.id
            LIMIT 5
        ) AS sample;

        RAISE EXCEPTION
            'Cannot enforce answer-attempt enrollment consistency: % mismatched attempt(s). Examples: %',
            v_invalid_count,
            coalesce(v_examples, 'unavailable')
            USING
                ERRCODE = '23514',
                HINT = 'Resolve the listed answer/enrollment mismatches without losing learner data, then rerun this migration. No rows were changed by this migration.';
    END IF;
END;
$$;

ALTER TABLE public.student_answers
    ADD CONSTRAINT student_answers_id_enrollment_uq
    UNIQUE (id, enrollment_id);

ALTER TABLE public.answer_attempts
    ADD CONSTRAINT answer_attempts_answer_enrollment_fk
    FOREIGN KEY (answer_id, enrollment_id)
    REFERENCES public.student_answers (id, enrollment_id)
    ON DELETE RESTRICT;
