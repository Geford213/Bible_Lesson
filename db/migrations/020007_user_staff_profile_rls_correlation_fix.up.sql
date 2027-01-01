-- 020007: keep the current staff-profile row separate from the Auth projection row.
-- In 020004, the unqualified staff_id inside the projection subquery could
-- resolve to authz_projection.staff_id. That made the "own profile or admin"
-- predicate true for curators on every projection-visible profile.
-- Keep self access as an outer-row comparison and evaluate administrator
-- directory access in a separate EXISTS. Do not change the already-applied
-- 020004 migration: the migration stream is append-only.
SET LOCAL ROLE user_owner;

DROP POLICY IF EXISTS user_staff_profiles_read_scope
    ON "user".staff_profiles;

CREATE POLICY user_staff_profiles_read_scope
    ON "user".staff_profiles
    FOR SELECT TO user_runtime
    USING (
        "user".verified_context('service') IS NOT NULL
        OR (
            staff_id = COALESCE(
                ("user".verified_context('actor')->>'actor_staff_id')::bigint,
                -1
            )
            AND EXISTS (
                SELECT 1
                FROM "user".staff_authorization_projection actor_authz
                WHERE actor_authz.auth_status = 'active'
                  AND actor_authz.authorization_revision = COALESCE(
                      ("user".verified_context('actor')->>'authorization_revision')::bigint,
                      -1
                  )
                  AND actor_authz.staff_id = COALESCE(
                      ("user".verified_context('actor')->>'actor_staff_id')::bigint,
                      -1
                  )
                  AND actor_authz.role_codes && ARRAY['administrator', 'curator']::text[]
            )
        )
        OR EXISTS (
            SELECT 1
            FROM "user".staff_authorization_projection admin_authz
            WHERE admin_authz.auth_status = 'active'
              AND admin_authz.authorization_revision = COALESCE(
                  ("user".verified_context('actor')->>'authorization_revision')::bigint,
                  -1
              )
              AND admin_authz.staff_id = COALESCE(
                  ("user".verified_context('actor')->>'actor_staff_id')::bigint,
                  -1
              )
              AND 'administrator' = ANY(admin_authz.role_codes)
        )
        OR (
            business_status = 'active'
            AND "user".verified_context('student') IS NOT NULL
            AND EXISTS (
                SELECT 1
                FROM "user".student_curator_assignments assignment
                WHERE assignment.curator_staff_id = staff_id
                  AND assignment.status = 'active'
                  AND assignment.student_id = COALESCE(
                      ("user".verified_context('student')->>'subject_id')::bigint,
                      -1
                  )
            )
        )
    );

RESET ROLE;
