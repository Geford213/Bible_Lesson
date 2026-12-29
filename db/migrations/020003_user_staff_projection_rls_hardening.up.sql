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

-- Only a trusted User service operation that has already accepted an Auth
-- response may mutate the local authorization projection. A signed actor
-- context is never sufficient to create or alter Auth-issued authorization.
DROP POLICY IF EXISTS user_staff_authorization_projection_insert
    ON "user".staff_authorization_projection;

CREATE POLICY user_staff_authorization_projection_insert
    ON "user".staff_authorization_projection
    FOR INSERT TO user_runtime
    WITH CHECK (
        "user".verified_context('service') IS NOT NULL
    );

DROP POLICY IF EXISTS user_staff_authorization_projection_update
    ON "user".staff_authorization_projection;

CREATE POLICY user_staff_authorization_projection_update
    ON "user".staff_authorization_projection
    FOR UPDATE TO user_runtime
    USING (
        "user".verified_context('service') IS NOT NULL
    )
    WITH CHECK (
        "user".verified_context('service') IS NOT NULL
    );
