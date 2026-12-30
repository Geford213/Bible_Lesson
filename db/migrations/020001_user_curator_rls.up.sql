-- 020001: enforce Auth actor role/revision and User curator assignment
-- isolation at the database row-policy boundary. This migration adds no tables
-- and never reads or modifies Auth/Lessons-owned relations.
SET LOCAL ROLE user_owner;

CREATE OR REPLACE FUNCTION "user".is_active_staff_actor(required_role text DEFAULT NULL)
RETURNS boolean
LANGUAGE plpgsql
STABLE
SECURITY INVOKER
SET search_path = pg_catalog, "user"
AS $function$
DECLARE
    actor_context jsonb;
    actor_id bigint;
    actor_revision bigint;
BEGIN
    actor_context := "user".verified_context('actor');
    IF actor_context IS NULL THEN
        RETURN false;
    END IF;

    IF required_role IS NOT NULL
       AND required_role NOT IN ('administrator', 'curator') THEN
        RETURN false;
    END IF;

    BEGIN
        actor_id := (actor_context->>'actor_staff_id')::bigint;
        actor_revision := (actor_context->>'authorization_revision')::bigint;
    EXCEPTION WHEN OTHERS THEN
        RETURN false;
    END;

    IF actor_id <= 0 OR actor_revision <= 0 THEN
        RETURN false;
    END IF;

    RETURN EXISTS (
        SELECT 1
        FROM "user".staff_authorization_projection authz_projection
        JOIN "user".staff_profiles profile
          ON profile.staff_id = authz_projection.staff_id
        WHERE authz_projection.staff_id = actor_id
          AND authz_projection.auth_status = 'active'
          AND authz_projection.authorization_revision = actor_revision
          AND profile.business_status = 'active'
          AND (required_role IS NULL OR required_role = ANY(authz_projection.role_codes))
    );
END
$function$;

CREATE OR REPLACE FUNCTION "user".can_access_student(requested_student_id bigint)
RETURNS boolean
LANGUAGE plpgsql
STABLE
SECURITY INVOKER
SET search_path = pg_catalog, "user"
AS $function$
DECLARE
    student_context jsonb;
    actor_context jsonb;
    student_subject_id bigint;
    actor_id bigint;
BEGIN
    IF requested_student_id IS NULL OR requested_student_id <= 0 THEN
        RETURN false;
    END IF;

    student_context := "user".verified_context('student');
    IF student_context IS NOT NULL THEN
        IF COALESCE(student_context->>'subject_id', '') !~ '^[1-9][0-9]*$' THEN
            RETURN false;
        END IF;
        student_subject_id := (student_context->>'subject_id')::bigint;
        RETURN student_subject_id = requested_student_id;
    END IF;

    IF "user".verified_context('service') IS NOT NULL
       OR "user".verified_context('system_operation') IS NOT NULL THEN
        RETURN true;
    END IF;

    actor_context := "user".verified_context('actor');
    IF actor_context IS NULL
       OR COALESCE(actor_context->>'actor_staff_id', '') !~ '^[1-9][0-9]*$' THEN
        RETURN false;
    END IF;
    actor_id := (actor_context->>'actor_staff_id')::bigint;

    IF "user".is_active_staff_actor('administrator') THEN
        RETURN true;
    END IF;

    IF NOT "user".is_active_staff_actor('curator') THEN
        RETURN false;
    END IF;

    RETURN EXISTS (
        SELECT 1
        FROM "user".student_curator_assignments assignment
        WHERE assignment.student_id = requested_student_id
          AND assignment.curator_staff_id = actor_id
          AND assignment.status = 'active'
    );
END
$function$;

-- Staff can read the Auth projection only through a valid, current Auth actor
-- revision (or the trusted User service). This is a read model, not authority.
DROP POLICY IF EXISTS user_staff_authorization_projection_read
    ON "user".staff_authorization_projection;
-- This projection is the local input to the actor-role verifier. Its policy
-- must not call is_active_staff_actor itself (that would recurse); API handlers
-- expose only the current actor's snapshot after Auth validation.
CREATE POLICY user_staff_authorization_projection_read
    ON "user".staff_authorization_projection
    FOR SELECT TO user_runtime
    USING (
        "user".verified_context('actor') IS NOT NULL
        OR "user".verified_context('service') IS NOT NULL
        OR EXISTS (
            SELECT 1
            FROM "user".student_curator_assignments assignment
            WHERE assignment.curator_staff_id = staff_id
              AND assignment.status = 'active'
              AND assignment.student_id = COALESCE(
                  ("user".verified_context('student')->>'subject_id')::bigint, -1
              )
        )
    );

-- Curators may see only their own active assignment rows. Administrators may
-- see all; student context sees only its own assignments; service is trusted.
DROP POLICY IF EXISTS user_student_curator_assignments_read
    ON "user".student_curator_assignments;
CREATE POLICY user_student_curator_assignments_read
    ON "user".student_curator_assignments
    FOR SELECT TO user_runtime
    USING (
        student_id = COALESCE(
            ("user".verified_context('student')->>'subject_id')::bigint, -1
        )
        OR "user".verified_context('service') IS NOT NULL
        OR (
            "user".is_active_staff_actor('administrator')
        )
        OR (
            "user".is_active_staff_actor('curator')
            AND curator_staff_id = COALESCE(
                ("user".verified_context('actor')->>'actor_staff_id')::bigint, -1
            )
        )
    );

DROP POLICY IF EXISTS user_student_curator_assignments_insert
    ON "user".student_curator_assignments;
CREATE POLICY user_student_curator_assignments_insert
    ON "user".student_curator_assignments
    FOR INSERT TO user_runtime
    WITH CHECK (
        "user".verified_context('service') IS NOT NULL
        OR "user".is_active_staff_actor('administrator')
    );

DROP POLICY IF EXISTS user_student_curator_assignments_update
    ON "user".student_curator_assignments;
CREATE POLICY user_student_curator_assignments_update
    ON "user".student_curator_assignments
    FOR UPDATE TO user_runtime
    USING (
        "user".verified_context('service') IS NOT NULL
        OR "user".is_active_staff_actor('administrator')
    )
    WITH CHECK (
        "user".verified_context('service') IS NOT NULL
        OR "user".is_active_staff_actor('administrator')
    );

DROP POLICY IF EXISTS user_student_curator_assignments_delete
    ON "user".student_curator_assignments;
CREATE POLICY user_student_curator_assignments_delete
    ON "user".student_curator_assignments
    FOR DELETE TO user_runtime
    USING (
        "user".verified_context('service') IS NOT NULL
        OR "user".is_active_staff_actor('administrator')
    );

-- Student identity reads/writes require the student's own signed context,
-- an active assigned curator, an active administrator or a trusted service.
DROP POLICY IF EXISTS user_students_signed_scope ON "user".students;
CREATE POLICY user_students_signed_scope
    ON "user".students
    FOR ALL TO user_runtime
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

-- Conversations, their members and all child records follow the same student
-- authorization decision. No actor is allowed by virtue of having a signed
-- token alone; the live Auth revision and User assignment must also match.
DROP POLICY IF EXISTS user_conversations_read ON "user".conversations;
CREATE POLICY user_conversations_read
    ON "user".conversations
    FOR SELECT TO user_runtime
    USING (
        "user".can_access_student(student_id)
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversations_student_insert ON "user".conversations;
CREATE POLICY user_conversations_student_insert
    ON "user".conversations
    FOR INSERT TO user_runtime
    WITH CHECK (
        (
            "user".can_access_student(student_id)
            AND assigned_curator_staff_id IS NULL
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversations_staff_update ON "user".conversations;
CREATE POLICY user_conversations_staff_update
    ON "user".conversations
    FOR UPDATE TO user_runtime
    USING (
        "user".can_access_student(student_id)
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    )
    WITH CHECK (
        "user".can_access_student(student_id)
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversations_staff_delete ON "user".conversations;
CREATE POLICY user_conversations_staff_delete
    ON "user".conversations
    FOR DELETE TO user_runtime
    USING (
        "user".can_access_student(student_id)
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_participants_read
    ON "user".conversation_participants;
CREATE POLICY user_conversation_participants_read
    ON "user".conversation_participants
    FOR SELECT TO user_runtime
    USING (
        EXISTS (
            SELECT 1
            FROM "user".conversations conversation
            WHERE conversation.id = conversation_id
              AND "user".can_access_student(conversation.student_id)
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_participants_student_insert
    ON "user".conversation_participants;
CREATE POLICY user_conversation_participants_student_insert
    ON "user".conversation_participants
    FOR INSERT TO user_runtime
    WITH CHECK (
        (
            student_id = COALESCE(
                ("user".verified_context('student')->>'subject_id')::bigint, -1
            )
            AND staff_id IS NULL
        )
        OR (
            staff_id IS NOT NULL
            AND EXISTS (
                SELECT 1
                FROM "user".conversations conversation
                WHERE conversation.id = conversation_id
                  AND "user".can_access_student(conversation.student_id)
            )
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_participants_staff_update
    ON "user".conversation_participants;
CREATE POLICY user_conversation_participants_staff_update
    ON "user".conversation_participants
    FOR UPDATE TO user_runtime
    USING (
        EXISTS (
            SELECT 1
            FROM "user".conversations conversation
            WHERE conversation.id = conversation_id
              AND "user".can_access_student(conversation.student_id)
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    )
    WITH CHECK (
        EXISTS (
            SELECT 1
            FROM "user".conversations conversation
            WHERE conversation.id = conversation_id
              AND "user".can_access_student(conversation.student_id)
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_participants_staff_delete
    ON "user".conversation_participants;
CREATE POLICY user_conversation_participants_staff_delete
    ON "user".conversation_participants
    FOR DELETE TO user_runtime
    USING (
        EXISTS (
            SELECT 1
            FROM "user".conversations conversation
            WHERE conversation.id = conversation_id
              AND "user".can_access_student(conversation.student_id)
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_messages_read
    ON "user".conversation_messages;
CREATE POLICY user_conversation_messages_read
    ON "user".conversation_messages
    FOR SELECT TO user_runtime
    USING (
        EXISTS (
            SELECT 1
            FROM "user".conversations conversation
            WHERE conversation.id = conversation_id
              AND "user".can_access_student(conversation.student_id)
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_messages_student_insert
    ON "user".conversation_messages;
CREATE POLICY user_conversation_messages_student_insert
    ON "user".conversation_messages
    FOR INSERT TO user_runtime
    WITH CHECK (
        (
            "user".verified_context('student') IS NOT NULL
            AND EXISTS (
                SELECT 1
                FROM "user".conversation_participants participant
                WHERE participant.id = sender_participant_id
                  AND participant.conversation_id = conversation_id
                  AND participant.student_id = COALESCE(
                      ("user".verified_context('student')->>'subject_id')::bigint, -1
                  )
                  AND participant.left_at IS NULL
            )
        )
        OR (
            "user".verified_context('actor') IS NOT NULL
            AND "user".can_access_student((
                SELECT conversation.student_id
                FROM "user".conversations conversation
                WHERE conversation.id = conversation_id
            ))
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_messages_staff_update
    ON "user".conversation_messages;
CREATE POLICY user_conversation_messages_staff_update
    ON "user".conversation_messages
    FOR UPDATE TO user_runtime
    USING (
        EXISTS (
            SELECT 1
            FROM "user".conversations conversation
            WHERE conversation.id = conversation_id
              AND "user".can_access_student(conversation.student_id)
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    )
    WITH CHECK (
        EXISTS (
            SELECT 1
            FROM "user".conversations conversation
            WHERE conversation.id = conversation_id
              AND "user".can_access_student(conversation.student_id)
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_messages_staff_delete
    ON "user".conversation_messages;
CREATE POLICY user_conversation_messages_staff_delete
    ON "user".conversation_messages
    FOR DELETE TO user_runtime
    USING (
        EXISTS (
            SELECT 1
            FROM "user".conversations conversation
            WHERE conversation.id = conversation_id
              AND "user".can_access_student(conversation.student_id)
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_reads_read
    ON "user".conversation_message_reads;
CREATE POLICY user_conversation_reads_read
    ON "user".conversation_message_reads
    FOR SELECT TO user_runtime
    USING (
        EXISTS (
            SELECT 1
            FROM "user".conversations conversation
            WHERE conversation.id = conversation_id
              AND "user".can_access_student(conversation.student_id)
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_reads_student_insert
    ON "user".conversation_message_reads;
CREATE POLICY user_conversation_reads_student_insert
    ON "user".conversation_message_reads
    FOR INSERT TO user_runtime
    WITH CHECK (
        (
            "user".verified_context('student') IS NOT NULL
            AND EXISTS (
                SELECT 1
                FROM "user".conversation_participants participant
                WHERE participant.id = participant_id
                  AND participant.conversation_id = conversation_id
                  AND participant.student_id = COALESCE(
                      ("user".verified_context('student')->>'subject_id')::bigint, -1
                  )
            )
        )
        OR (
            "user".verified_context('actor') IS NOT NULL
            AND EXISTS (
                SELECT 1
                FROM "user".conversations conversation
                WHERE conversation.id = conversation_id
                  AND "user".can_access_student(conversation.student_id)
            )
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_reads_staff_update
    ON "user".conversation_message_reads;
CREATE POLICY user_conversation_reads_staff_update
    ON "user".conversation_message_reads
    FOR UPDATE TO user_runtime
    USING (
        EXISTS (
            SELECT 1 FROM "user".conversations conversation
            WHERE conversation.id = conversation_id
              AND "user".can_access_student(conversation.student_id)
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    )
    WITH CHECK (
        EXISTS (
            SELECT 1 FROM "user".conversations conversation
            WHERE conversation.id = conversation_id
              AND "user".can_access_student(conversation.student_id)
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_reads_staff_delete
    ON "user".conversation_message_reads;
CREATE POLICY user_conversation_reads_staff_delete
    ON "user".conversation_message_reads
    FOR DELETE TO user_runtime
    USING (
        EXISTS (
            SELECT 1 FROM "user".conversations conversation
            WHERE conversation.id = conversation_id
              AND "user".can_access_student(conversation.student_id)
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_deliveries_read
    ON "user".conversation_message_deliveries;
CREATE POLICY user_conversation_deliveries_read
    ON "user".conversation_message_deliveries
    FOR SELECT TO user_runtime
    USING (
        EXISTS (
            SELECT 1
            FROM "user".conversation_messages message
            JOIN "user".conversations conversation
              ON conversation.id = message.conversation_id
            WHERE message.id = message_id
              AND "user".can_access_student(conversation.student_id)
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_deliveries_staff_insert
    ON "user".conversation_message_deliveries;
CREATE POLICY user_conversation_deliveries_staff_insert
    ON "user".conversation_message_deliveries
    FOR INSERT TO user_runtime
    WITH CHECK (
        EXISTS (
            SELECT 1
            FROM "user".conversation_messages message
            JOIN "user".conversations conversation
              ON conversation.id = message.conversation_id
            WHERE message.id = message_id
              AND "user".can_access_student(conversation.student_id)
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_deliveries_staff_update
    ON "user".conversation_message_deliveries;
CREATE POLICY user_conversation_deliveries_staff_update
    ON "user".conversation_message_deliveries
    FOR UPDATE TO user_runtime
    USING (
        EXISTS (
            SELECT 1
            FROM "user".conversation_messages message
            JOIN "user".conversations conversation
              ON conversation.id = message.conversation_id
            WHERE message.id = message_id
              AND "user".can_access_student(conversation.student_id)
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    )
    WITH CHECK (
        EXISTS (
            SELECT 1
            FROM "user".conversation_messages message
            JOIN "user".conversations conversation
              ON conversation.id = message.conversation_id
            WHERE message.id = message_id
              AND "user".can_access_student(conversation.student_id)
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_deliveries_staff_delete
    ON "user".conversation_message_deliveries;
CREATE POLICY user_conversation_deliveries_staff_delete
    ON "user".conversation_message_deliveries
    FOR DELETE TO user_runtime
    USING (
        EXISTS (
            SELECT 1
            FROM "user".conversation_messages message
            JOIN "user".conversations conversation
              ON conversation.id = message.conversation_id
            WHERE message.id = message_id
              AND "user".can_access_student(conversation.student_id)
        )
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_response_waits_read
    ON "user".conversation_response_waits;
CREATE POLICY user_conversation_response_waits_read
    ON "user".conversation_response_waits
    FOR SELECT TO user_runtime
    USING (
        "user".can_access_student((
            SELECT conversation.student_id
            FROM "user".conversations conversation
            WHERE conversation.id = conversation_id
        ))
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_response_waits_staff_insert
    ON "user".conversation_response_waits;
CREATE POLICY user_conversation_response_waits_staff_insert
    ON "user".conversation_response_waits
    FOR INSERT TO user_runtime
    WITH CHECK (
        "user".can_access_student((
            SELECT conversation.student_id
            FROM "user".conversations conversation
            WHERE conversation.id = conversation_id
        ))
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_response_waits_staff_update
    ON "user".conversation_response_waits;
CREATE POLICY user_conversation_response_waits_staff_update
    ON "user".conversation_response_waits
    FOR UPDATE TO user_runtime
    USING (
        "user".can_access_student((
            SELECT conversation.student_id
            FROM "user".conversations conversation
            WHERE conversation.id = conversation_id
        ))
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    )
    WITH CHECK (
        "user".can_access_student((
            SELECT conversation.student_id
            FROM "user".conversations conversation
            WHERE conversation.id = conversation_id
        ))
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_conversation_response_waits_staff_delete
    ON "user".conversation_response_waits;
CREATE POLICY user_conversation_response_waits_staff_delete
    ON "user".conversation_response_waits
    FOR DELETE TO user_runtime
    USING (
        "user".can_access_student((
            SELECT conversation.student_id
            FROM "user".conversations conversation
            WHERE conversation.id = conversation_id
        ))
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_student_chat_modes_signed_scope
    ON "user".student_chat_modes;
CREATE POLICY user_student_chat_modes_signed_scope
    ON "user".student_chat_modes
    FOR ALL TO user_runtime
    USING (
        "user".can_access_student(student_id)
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    )
    WITH CHECK (
        "user".can_access_student(student_id)
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_staff_event_deliveries_signed_scope
    ON "user".staff_event_notification_deliveries;
CREATE POLICY user_staff_event_deliveries_signed_scope
    ON "user".staff_event_notification_deliveries
    FOR ALL TO user_runtime
    USING (
        "user".can_access_student(student_id)
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    )
    WITH CHECK (
        "user".can_access_student(student_id)
        OR "user".verified_context('service') IS NOT NULL
        OR "user".verified_context('system_operation') IS NOT NULL
    );

DROP POLICY IF EXISTS user_staff_authorization_projection_insert
    ON "user".staff_authorization_projection;
CREATE POLICY user_staff_authorization_projection_insert
    ON "user".staff_authorization_projection
    FOR INSERT TO user_runtime
    WITH CHECK ("user".verified_context('service') IS NOT NULL);

DROP POLICY IF EXISTS user_staff_authorization_projection_update
    ON "user".staff_authorization_projection;
CREATE POLICY user_staff_authorization_projection_update
    ON "user".staff_authorization_projection
    FOR UPDATE TO user_runtime
    USING ("user".verified_context('service') IS NOT NULL)
    WITH CHECK ("user".verified_context('service') IS NOT NULL);

REVOKE ALL ON FUNCTION "user".is_active_staff_actor(text) FROM PUBLIC;
REVOKE ALL ON FUNCTION "user".can_access_student(bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION "user".is_active_staff_actor(text) TO user_runtime;
GRANT EXECUTE ON FUNCTION "user".can_access_student(bigint) TO user_runtime;
