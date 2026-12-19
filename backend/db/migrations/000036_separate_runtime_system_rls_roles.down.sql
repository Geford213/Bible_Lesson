-- Restore the legacy GUC-based function for compatibility with the
-- previous application version if this migration is rolled back.
CREATE OR REPLACE FUNCTION public.app_rls_can_access_student(
    p_student_id BIGINT,
    p_telegram_id BIGINT DEFAULT NULL
) RETURNS BOOLEAN
LANGUAGE SQL
STABLE
PARALLEL SAFE
AS $$
    SELECT current_user <> 'bible_runtime'
        OR COALESCE(current_setting('app.rls_system_access', true) = 'on', FALSE)
        OR p_student_id = NULLIF(current_setting('app.rls_student_id', true), '')::BIGINT
        OR (
            p_telegram_id IS NOT NULL
            AND p_telegram_id = NULLIF(current_setting('app.rls_telegram_id', true), '')::BIGINT
        )
$$;

GRANT EXECUTE ON FUNCTION public.app_rls_can_access_student(BIGINT, BIGINT)
    TO bible_runtime;
