-- A course's publication timestamp must agree with its lifecycle status.
-- Lock writes while checking existing rows and installing the constraint so no
-- concurrent insert/update can introduce another inconsistent state.
LOCK TABLE public.courses IN SHARE ROW EXCLUSIVE MODE;

DO $$
DECLARE
    v_invalid_count BIGINT;
    v_examples TEXT;
BEGIN
    SELECT count(*)
    INTO v_invalid_count
    FROM public.courses
    WHERE NOT (
        (status = 'draft' AND published_at IS NULL)
        OR (status IN ('published', 'archived') AND published_at IS NOT NULL)
    );

    IF v_invalid_count > 0 THEN
        SELECT string_agg(
            format(
                'course_id=%s slug=%s status=%s published_at=%s',
                sample.id,
                sample.slug,
                sample.status,
                sample.published_at
            ),
            '; ' ORDER BY sample.id
        )
        INTO v_examples
        FROM (
            SELECT id, slug, status, published_at
            FROM public.courses
            WHERE NOT (
                (status = 'draft' AND published_at IS NULL)
                OR (status IN ('published', 'archived') AND published_at IS NOT NULL)
            )
            ORDER BY id
            LIMIT 5
        ) AS sample;

        RAISE EXCEPTION
            'Cannot enforce course publication timestamp consistency: % invalid course(s). Examples: %',
            v_invalid_count,
            coalesce(v_examples, 'unavailable')
            USING
                ERRCODE = '23514',
                HINT = 'Review the listed courses and reconcile their lifecycle status and publication timestamp without losing course data, then rerun this migration. No rows were changed by this migration.';
    END IF;
END;
$$;

ALTER TABLE public.courses
    ADD CONSTRAINT courses_publication_timestamp_chk
    CHECK (
        (status = 'draft' AND published_at IS NULL)
        OR (status IN ('published', 'archived') AND published_at IS NOT NULL)
    );
