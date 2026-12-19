-- Separate trusted service access from ordinary student-scoped runtime access.
-- Role creation and membership are provisioned by backend/db/bootstrap/001_roles.sql.
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_roles
        WHERE rolname = 'bible_runtime'
          AND NOT rolsuper
          AND NOT rolbypassrls
    ) THEN
        RAISE EXCEPTION 'bible_runtime must be a non-superuser role without BYPASSRLS';
    END IF;

    IF NOT EXISTS (
        SELECT 1
        FROM pg_roles
        WHERE rolname = 'bible_system'
          AND NOT rolsuper
          AND rolbypassrls
    ) THEN
        RAISE EXCEPTION 'bible_system must be a separate non-superuser role with BYPASSRLS';
    END IF;

    IF NOT pg_has_role('bible_system', 'bible_runtime', 'USAGE') THEN
        RAISE EXCEPTION 'bible_system must inherit bible_runtime application DML privileges';
    END IF;

    IF pg_has_role('bible_runtime', 'bible_system', 'USAGE') THEN
        RAISE EXCEPTION 'bible_runtime must not inherit the trusted bible_system role';
    END IF;
END
$$;

-- app.rls_system_access was a user-settable custom GUC and therefore could not
-- serve as a trusted bypass switch. Only the distinct bible_system login may
-- perform unscoped service work; bible_runtime must carry an explicit student
-- identity for rows protected by RLS.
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
