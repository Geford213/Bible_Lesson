-- 020003 breaks the indirect policy recursion between the Auth
-- authorization projection and student curator assignments. A staff actor
-- reads only its own current projection row; signed User service context may
-- read the directory projection after application-level authorization.
SET LOCAL ROLE user_owner;

DROP POLICY IF EXISTS user_staff_authorization_projection_read
    ON "user".staff_authorization_projection;

CREATE POLICY user_staff_authorization_projection_read
    ON "user".staff_authorization_projection
    FOR SELECT TO user_runtime
    USING (
        "user".verified_context('service') IS NOT NULL
        OR (
            "user".verified_context('actor') IS NOT NULL
            AND staff_id = COALESCE(
                ("user".verified_context('actor')->>'actor_staff_id')::bigint,
                -1
            )
            AND authorization_revision = COALESCE(
                ("user".verified_context('actor')->>'authorization_revision')::bigint,
                -1
            )
        )
    );
