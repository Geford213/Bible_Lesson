-- Preserve the role-based trust boundary when rolling back migration 000036.
-- The legacy global access switch was user-settable and must never grant
-- bible_runtime access to rows outside its explicit student scope.
CREATE OR REPLACE FUNCTION public.app_rls_can_access_student(
    p_student_id BIGINT,
    p_telegram_id BIGINT DEFAULT NULL
) RETURNS BOOLEAN
LANGUAGE SQL
STABLE
PARALLEL SAFE
AS $$
    SELECT current_user IN ('bible_system', 'bible_migrator')
        OR COALESCE(
            p_student_id = NULLIF(current_setting('app.rls_student_id', true), '')::BIGINT
            OR (
                p_telegram_id IS NOT NULL
                AND p_telegram_id = NULLIF(current_setting('app.rls_telegram_id', true), '')::BIGINT
            ),
            FALSE
        )
$$;

GRANT EXECUTE ON FUNCTION public.app_rls_can_access_student(BIGINT, BIGINT)
    TO bible_runtime;
