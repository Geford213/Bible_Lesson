-- 020004: split staff-profile and Student CRUD policies by operation.
-- A signed actor token alone must never expose the staff directory or grant
-- broad writes. Curators may read their own profile and the profile assigned
-- to their student; administrators may read the directory using their current
-- Auth projection. Student hard-delete and creation are service/admin-only.
SET LOCAL ROLE user_owner;

DROP POLICY IF EXISTS user_staff_profiles_signed_scope
    ON "user".staff_profiles;

CREATE POLICY user_staff_profiles_read_scope
    ON "user".staff_profiles
    FOR SELECT TO user_runtime
    USING (
        "user".verified_context('service') IS NOT NULL
        OR (
            "user".verified_context('actor') IS NOT NULL
            AND (
                staff_id = COALESCE(
                    ("user".verified_context('actor')->>'actor_staff_id')::bigint,
                    -1
                )
                OR EXISTS (
                    SELECT 1
                    FROM "user".staff_authorization_projection authorization
                    WHERE authorization.staff_id = COALESCE(
                        ("user".verified_context('actor')->>'actor_staff_id')::bigint,
                        -1
                    )
                      AND authorization.auth_status = 'active'
                      AND authorization.authorization_revision = COALESCE(
                          ("user".verified_context('actor')->>'authorization_revision')::bigint,
                          -1
                      )
                      AND 'administrator' = ANY(authorization.role_codes)
                )
            )
        )
        OR (
            "user".verified_context('student') IS NOT NULL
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

CREATE POLICY user_staff_profiles_insert_scope
    ON "user".staff_profiles
    FOR INSERT TO user_runtime
    WITH CHECK (
        "user".verified_context('service') IS NOT NULL
        OR EXISTS (
            SELECT 1
            FROM "user".staff_authorization_projection authorization
            WHERE authorization.staff_id = COALESCE(
                ("user".verified_context('actor')->>'actor_staff_id')::bigint,
                -1
            )
              AND authorization.auth_status = 'active'
              AND authorization.authorization_revision = COALESCE(
                  ("user".verified_context('actor')->>'authorization_revision')::bigint,
                  -1
              )
              AND 'administrator' = ANY(authorization.role_codes)
        )
    );

CREATE POLICY user_staff_profiles_update_scope
    ON "user".staff_profiles
    FOR UPDATE TO user_runtime
    USING (
        "user".verified_context('service') IS NOT NULL
        OR EXISTS (
            SELECT 1
            FROM "user".staff_authorization_projection authorization
            WHERE authorization.staff_id = COALESCE(
                ("user".verified_context('actor')->>'actor_staff_id')::bigint,
                -1
            )
              AND authorization.auth_status = 'active'
              AND authorization.authorization_revision = COALESCE(
                  ("user".verified_context('actor')->>'authorization_revision')::bigint,
                  -1
              )
              AND 'administrator' = ANY(authorization.role_codes)
        )
    )
    WITH CHECK (
        "user".verified_context('service') IS NOT NULL
        OR EXISTS (
            SELECT 1
            FROM "user".staff_authorization_projection authorization
            WHERE authorization.staff_id = COALESCE(
                ("user".verified_context('actor')->>'actor_staff_id')::bigint,
                -1
            )
              AND authorization.auth_status = 'active'
              AND authorization.authorization_revision = COALESCE(
                  ("user".verified_context('actor')->>'authorization_revision')::bigint,
                  -1
              )
              AND 'administrator' = ANY(authorization.role_codes)
        )
    );

CREATE POLICY user_staff_profiles_delete_scope
    ON "user".staff_profiles
    FOR DELETE TO user_runtime
    USING (
        "user".verified_context('service') IS NOT NULL
        OR EXISTS (
            SELECT 1
            FROM "user".staff_authorization_projection authorization
            WHERE authorization.staff_id = COALESCE(
                ("user".verified_context('actor')->>'actor_staff_id')::bigint,
                -1
            )
              AND authorization.auth_status = 'active'
              AND authorization.authorization_revision = COALESCE(
                  ("user".verified_context('actor')->>'authorization_revision')::bigint,
                  -1
              )
              AND 'administrator' = ANY(authorization.role_codes)
        )
    );

-- Split Student identity operations: a current Student can read/update only
-- its own row; an assigned curator can read/update only that student's row;
-- administrators and the trusted User service can operate across rows.
DROP POLICY IF EXISTS user_students_signed_scope ON "user".students;

CREATE POLICY user_students_read_scope
    ON "user".students
    FOR SELECT TO user_runtime
    USING (
        "user".can_access_student(id)
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

CREATE POLICY user_students_update_scope
    ON "user".students
    FOR UPDATE TO user_runtime
    USING (
        "user".can_access_student(id)
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    )
    WITH CHECK (
        "user".can_access_student(id)
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

CREATE POLICY user_students_insert_scope
    ON "user".students
    FOR INSERT TO user_runtime
    WITH CHECK (
        "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
        OR EXISTS (
            SELECT 1
            FROM "user".staff_authorization_projection authorization
            WHERE authorization.staff_id = COALESCE(
                ("user".verified_context('actor')->>'actor_staff_id')::bigint,
                -1
            )
              AND authorization.auth_status = 'active'
              AND authorization.authorization_revision = COALESCE(
                  ("user".verified_context('actor')->>'authorization_revision')::bigint,
                  -1
              )
              AND 'administrator' = ANY(authorization.role_codes)
        )
    );

CREATE POLICY user_students_delete_scope
    ON "user".students
    FOR DELETE TO user_runtime
    USING (
        "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
        OR EXISTS (
            SELECT 1
            FROM "user".staff_authorization_projection authorization
            WHERE authorization.staff_id = COALESCE(
                ("user".verified_context('actor')->>'actor_staff_id')::bigint,
                -1
            )
              AND authorization.auth_status = 'active'
              AND authorization.authorization_revision = COALESCE(
                  ("user".verified_context('actor')->>'authorization_revision')::bigint,
                  -1
              )
              AND 'administrator' = ANY(authorization.role_codes)
        )
    );

RESET ROLE;
