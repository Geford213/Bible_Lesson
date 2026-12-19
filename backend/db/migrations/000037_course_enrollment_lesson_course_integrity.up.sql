-- Keep every frozen lesson inside the curriculum of its course run.
-- The extra course_id column is derived from the parent run by a trigger, so
-- existing INSERT statements can continue to specify the original four columns.
LOCK TABLE public.course_enrollments, public.course_enrollment_lessons, public.course_lessons
    IN SHARE ROW EXCLUSIVE MODE;

DO $$
DECLARE
    v_invalid_count BIGINT;
    v_examples TEXT;
BEGIN
    SELECT count(*)
    INTO v_invalid_count
    FROM public.course_enrollment_lessons AS snapshot
    JOIN public.course_enrollments AS enrollment
      ON enrollment.id = snapshot.course_enrollment_id
    WHERE NOT EXISTS (
        SELECT 1
        FROM public.course_lessons AS curriculum
        WHERE curriculum.course_id = enrollment.course_id
          AND curriculum.lesson_id = snapshot.lesson_id
    );

    IF v_invalid_count > 0 THEN
        SELECT string_agg(
            format(
                'course_enrollment_id=%s course_id=%s lesson_id=%s',
                sample.course_enrollment_id,
                sample.course_id,
                sample.lesson_id
            ),
            '; ' ORDER BY sample.course_enrollment_id, sample.lesson_id
        )
        INTO v_examples
        FROM (
            SELECT
                snapshot.course_enrollment_id,
                enrollment.course_id,
                snapshot.lesson_id
            FROM public.course_enrollment_lessons AS snapshot
            JOIN public.course_enrollments AS enrollment
              ON enrollment.id = snapshot.course_enrollment_id
            WHERE NOT EXISTS (
                SELECT 1
                FROM public.course_lessons AS curriculum
                WHERE curriculum.course_id = enrollment.course_id
                  AND curriculum.lesson_id = snapshot.lesson_id
            )
            ORDER BY snapshot.course_enrollment_id, snapshot.lesson_id
            LIMIT 5
        ) AS sample;

        RAISE EXCEPTION
            'Cannot enforce course lesson snapshot consistency: % invalid row(s). Examples: %',
            v_invalid_count,
            coalesce(v_examples, 'unavailable')
            USING
                ERRCODE = '23514',
                HINT = 'Review the listed course snapshots and resolve mismatches without deleting learner progress. No rows were changed by this migration.';
    END IF;
END;
$$;

ALTER TABLE public.course_enrollments
    ADD CONSTRAINT course_enrollments_id_course_uq
    UNIQUE (id, course_id);

ALTER TABLE public.course_enrollment_lessons
    ADD COLUMN course_id BIGINT;

UPDATE public.course_enrollment_lessons AS snapshot
SET course_id = enrollment.course_id
FROM public.course_enrollments AS enrollment
WHERE enrollment.id = snapshot.course_enrollment_id;

ALTER TABLE public.course_enrollment_lessons
    ALTER COLUMN course_id SET NOT NULL,
    ADD CONSTRAINT course_enrollment_lessons_course_enrollment_fk
        FOREIGN KEY (course_enrollment_id, course_id)
        REFERENCES public.course_enrollments (id, course_id)
        ON DELETE RESTRICT
        ON UPDATE RESTRICT,
;


-- Keep the denormalized course_id derived from the selected course run.
-- FOR KEY SHARE prevents the parent row from changing while the snapshot row
-- is being inserted or reassigned; the composite FKs enforce the relation after.
CREATE FUNCTION public.set_course_enrollment_lesson_course_id()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
    parent_course_id BIGINT;
BEGIN
    SELECT enrollment.course_id
      INTO parent_course_id
    FROM public.course_enrollments AS enrollment
    WHERE enrollment.id = NEW.course_enrollment_id
    FOR KEY SHARE;

    IF NOT FOUND THEN
        RAISE EXCEPTION 'course enrollment % does not exist', NEW.course_enrollment_id
            USING ERRCODE = '23503';
    END IF;

    -- Validate membership at snapshot creation/reassignment time. The key-share
    -- lock prevents a concurrent removal until this transaction commits; later
    -- curriculum edits remain allowed and do not rewrite historical snapshots.
    PERFORM 1
    FROM public.course_lessons AS curriculum
    WHERE curriculum.course_id = parent_course_id
      AND curriculum.lesson_id = NEW.lesson_id
    FOR KEY SHARE;

    IF NOT FOUND THEN
        RAISE EXCEPTION
            'lesson % is not included in course %',
            NEW.lesson_id,
            parent_course_id
            USING
                ERRCODE = '23503',
                CONSTRAINT = 'course_enrollment_lessons_course_lesson_fk';
    END IF;

    NEW.course_id := parent_course_id;
    RETURN NEW;
END;
$$;

CREATE TRIGGER course_enrollment_lessons_course_id_trg
    BEFORE INSERT OR UPDATE OF course_enrollment_id, lesson_id, course_id
    ON public.course_enrollment_lessons
    FOR EACH ROW
    EXECUTE FUNCTION public.set_course_enrollment_lesson_course_id();
