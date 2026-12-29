BEGIN;

SET LOCAL ROLE user_owner;

-- Keep effective permissions alongside roles so the projection is a
-- faithful, versioned read model of the complete Auth snapshot.
ALTER TABLE "user".staff_authorization_projection
    ADD COLUMN permission_codes text[] NOT NULL DEFAULT ARRAY[]::text[];
ALTER TABLE "user".staff_authorization_projection
    ADD CONSTRAINT user_staff_auth_permission_codes_count
    CHECK (pg_catalog.cardinality(permission_codes) <= 256);


-- Durable User-side intent record. The original Auth target revision is fixed
-- before the first Auth call so an ambiguous response can be replayed after a
-- process restart without deriving a new Auth command from a newer revision.
CREATE TABLE "user".staff_authorization_commands (
    idempotency_key text PRIMARY KEY,
    actor_staff_id bigint NOT NULL,
    target_staff_id bigint NOT NULL,
    operation text NOT NULL,
    role_code text NOT NULL,
    expected_authorization_revision bigint NOT NULL,
    resulting_authorization_revision bigint,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    completed_at timestamptz,
    CONSTRAINT user_staff_auth_command_key_format
        CHECK (idempotency_key ~ '^[0-9a-f]{64}$'),
    CONSTRAINT user_staff_auth_command_actor_target
        CHECK (actor_staff_id > 0 AND target_staff_id > 0 AND actor_staff_id <> target_staff_id),
    CONSTRAINT user_staff_auth_command_operation
        CHECK (operation IN ('grant', 'revoke')),
    CONSTRAINT user_staff_auth_command_role
        CHECK (role_code IN ('administrator', 'curator')),
    CONSTRAINT user_staff_auth_command_expected_revision
        CHECK (expected_authorization_revision > 0),
    CONSTRAINT user_staff_auth_command_result_revision
        CHECK (
            resulting_authorization_revision IS NULL
            OR (
                resulting_authorization_revision >= expected_authorization_revision
                AND resulting_authorization_revision - expected_authorization_revision <= 1
            )
        ),
    CONSTRAINT user_staff_auth_command_completion
        CHECK ((resulting_authorization_revision IS NULL AND completed_at IS NULL)
            OR (resulting_authorization_revision IS NOT NULL AND completed_at IS NOT NULL))
);

CREATE INDEX user_staff_auth_commands_target_created_idx
    ON "user".staff_authorization_commands (target_staff_id, created_at DESC);

ALTER TABLE "user".staff_authorization_commands ENABLE ROW LEVEL SECURITY;
ALTER TABLE "user".staff_authorization_commands FORCE ROW LEVEL SECURITY;

-- Only trusted User service code may reserve or complete durable commands.
-- Staff actor contexts cannot forge or alter the command ledger.
CREATE POLICY user_staff_authorization_commands_service_only
    ON "user".staff_authorization_commands
    FOR ALL TO user_runtime
    USING ("user".verified_context('service') IS NOT NULL)
    WITH CHECK ("user".verified_context('service') IS NOT NULL);

REVOKE ALL ON "user".staff_authorization_commands FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE ON "user".staff_authorization_commands TO user_runtime;

COMMIT;
