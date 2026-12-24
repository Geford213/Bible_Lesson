-- Analytics consumes a durable, privacy-minimized event stream. Source
-- transactions only append to this outbox; ingestion happens asynchronously.
CREATE TABLE public.integration_events_outbox (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    event_type TEXT NOT NULL CHECK (event_type IN (
        'identity.student_registered',
        'identity.student_status_changed',
        'mentorship.curator_assigned',
        'mentorship.curator_assignment_ended',
        'learning.course_run_started',
        'learning.course_run_completed',
        'learning.lesson_completed',
        'learning.answer_attempt_submitted',
        'learning.answer_attempt_evaluated',
        'mentorship.answer_attempt_reviewed',
        'conversations.message_sent'
    )),
    aggregate_type TEXT NOT NULL CHECK (length(btrim(aggregate_type)) > 0),
    aggregate_id BIGINT NOT NULL CHECK (aggregate_id > 0),
    payload JSONB NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
    occurred_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    processed_at TIMESTAMPTZ
);

CREATE INDEX integration_events_outbox_pending_idx
    ON public.integration_events_outbox (id)
    WHERE processed_at IS NULL;

CREATE TABLE public.analytics_events (
    source_event_id BIGINT PRIMARY KEY
        REFERENCES public.integration_events_outbox(id) ON DELETE RESTRICT,
    event_type TEXT NOT NULL,
    aggregate_type TEXT NOT NULL,
    aggregate_id BIGINT NOT NULL,
    payload JSONB NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
    occurred_at TIMESTAMPTZ NOT NULL,
    ingested_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);

CREATE INDEX analytics_events_type_time_idx
    ON public.analytics_events (event_type, occurred_at DESC);

CREATE FUNCTION public.append_integration_event(
    p_event_type TEXT,
    p_aggregate_type TEXT,
    p_aggregate_id BIGINT,
    p_payload JSONB,
    p_occurred_at TIMESTAMPTZ
) RETURNS VOID
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, public
AS $$
BEGIN
    INSERT INTO public.integration_events_outbox (
        event_type, aggregate_type, aggregate_id, payload, occurred_at
    )
    VALUES (
        p_event_type, p_aggregate_type, p_aggregate_id,
        COALESCE(p_payload, '{}'::jsonb), COALESCE(p_occurred_at, clock_timestamp())
    );
END;
$$;

CREATE FUNCTION public.capture_analytics_event() RETURNS TRIGGER
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, public
AS $$
DECLARE
    v_student_id BIGINT;
    v_sender_type TEXT;
BEGIN
    IF TG_TABLE_NAME = 'students' THEN
        IF TG_OP = 'INSERT' THEN
            PERFORM public.append_integration_event(
                'identity.student_registered', 'student', NEW.id,
                jsonb_build_object('student_id', NEW.id, 'account_status', NEW.account_status),
                NEW.registered_at
            );
        ELSIF OLD.account_status IS DISTINCT FROM NEW.account_status THEN
            PERFORM public.append_integration_event(
                'identity.student_status_changed', 'student', NEW.id,
                jsonb_build_object(
                    'student_id', NEW.id,
                    'previous_status', OLD.account_status,
                    'account_status', NEW.account_status
                ),
                NEW.updated_at
            );
        END IF;

    ELSIF TG_TABLE_NAME = 'student_curator_assignments' THEN
        IF NEW.status = 'active' AND (TG_OP = 'INSERT' OR OLD.status IS DISTINCT FROM NEW.status) THEN
            PERFORM public.append_integration_event(
                'mentorship.curator_assigned', 'student', NEW.student_id,
                jsonb_build_object('student_id', NEW.student_id, 'curator_staff_id', NEW.curator_staff_id),
                NEW.assigned_at
            );
        ELSIF NEW.status = 'ended' AND (TG_OP = 'INSERT' OR OLD.status IS DISTINCT FROM NEW.status) THEN
            PERFORM public.append_integration_event(
                'mentorship.curator_assignment_ended', 'student', NEW.student_id,
                jsonb_build_object('student_id', NEW.student_id, 'curator_staff_id', NEW.curator_staff_id),
                COALESCE(NEW.ended_at, NEW.assigned_at)
            );
        END IF;

    ELSIF TG_TABLE_NAME = 'course_enrollments' THEN
        IF NEW.started_at IS NOT NULL AND (TG_OP = 'INSERT' OR OLD.started_at IS NULL) THEN
            PERFORM public.append_integration_event(
                'learning.course_run_started', 'course_enrollment', NEW.id,
                jsonb_build_object(
                    'course_enrollment_id', NEW.id, 'student_id', NEW.student_id,
                    'course_id', NEW.course_id, 'mode', NEW.mode
                ),
                NEW.started_at
            );
        END IF;
        IF NEW.status = 'completed' AND (TG_OP = 'INSERT' OR OLD.status IS DISTINCT FROM NEW.status) THEN
            PERFORM public.append_integration_event(
                'learning.course_run_completed', 'course_enrollment', NEW.id,
                jsonb_build_object(
                    'course_enrollment_id', NEW.id, 'student_id', NEW.student_id,
                    'course_id', NEW.course_id, 'mode', NEW.mode
                ),
                COALESCE(NEW.completed_at, NEW.updated_at)
            );
        END IF;

    ELSIF TG_TABLE_NAME = 'lesson_enrollments' THEN
        IF NEW.status = 'completed' AND (TG_OP = 'INSERT' OR OLD.status IS DISTINCT FROM NEW.status) THEN
            PERFORM public.append_integration_event(
                'learning.lesson_completed', 'lesson_enrollment', NEW.id,
                jsonb_build_object(
                    'lesson_enrollment_id', NEW.id, 'student_id', NEW.student_id,
                    'lesson_id', NEW.lesson_id, 'course_enrollment_id', NEW.course_enrollment_id
                ),
                COALESCE(NEW.completed_at, NEW.updated_at)
            );
        END IF;

    ELSIF TG_TABLE_NAME = 'answer_attempts' THEN
        SELECT enrollment.student_id
        INTO v_student_id
        FROM public.lesson_enrollments enrollment
        WHERE enrollment.id = NEW.enrollment_id;

        IF TG_OP = 'INSERT' THEN
            PERFORM public.append_integration_event(
                'learning.answer_attempt_submitted', 'answer_attempt', NEW.id,
                jsonb_build_object(
                    'answer_attempt_id', NEW.id, 'student_id', v_student_id,
                    'lesson_enrollment_id', NEW.enrollment_id, 'question_id', NEW.question_id
                ),
                NEW.created_at
            );
        ELSIF OLD.processing_status IS DISTINCT FROM NEW.processing_status
              AND NEW.processing_status IN ('completed', 'failed') THEN
            PERFORM public.append_integration_event(
                'learning.answer_attempt_evaluated', 'answer_attempt', NEW.id,
                jsonb_build_object(
                    'answer_attempt_id', NEW.id, 'student_id', v_student_id,
                    'lesson_enrollment_id', NEW.enrollment_id, 'question_id', NEW.question_id,
                    'processing_status', NEW.processing_status,
                    'evaluation_result', NEW.evaluation_result
                ),
                COALESCE(NEW.completed_at, NEW.created_at)
            );
        END IF;

    ELSIF TG_TABLE_NAME = 'answer_attempt_reviews' THEN
        SELECT enrollment.student_id
        INTO v_student_id
        FROM public.answer_attempts attempt
        JOIN public.lesson_enrollments enrollment ON enrollment.id = attempt.enrollment_id
        WHERE attempt.id = NEW.answer_attempt_id;

        PERFORM public.append_integration_event(
            'mentorship.answer_attempt_reviewed', 'answer_attempt', NEW.answer_attempt_id,
            jsonb_build_object(
                'answer_attempt_id', NEW.answer_attempt_id, 'student_id', v_student_id,
                'curator_staff_id', NEW.curator_staff_id, 'decision', NEW.decision
            ),
            NEW.reviewed_at
        );

    ELSIF TG_TABLE_NAME = 'conversation_messages' THEN
        SELECT conversation.student_id,
               CASE WHEN participant.student_id IS NOT NULL THEN 'student' ELSE 'staff' END
        INTO v_student_id, v_sender_type
        FROM public.conversations conversation
        JOIN public.conversation_participants participant
          ON participant.id = NEW.sender_participant_id
         AND participant.conversation_id = NEW.conversation_id
        WHERE conversation.id = NEW.conversation_id;

        PERFORM public.append_integration_event(
            'conversations.message_sent', 'conversation_message', NEW.id,
            jsonb_build_object(
                'message_id', NEW.id, 'conversation_id', NEW.conversation_id,
                'student_id', v_student_id, 'sender_type', v_sender_type,
                'message_type', NEW.message_type
            ),
            NEW.created_at
        );
    END IF;

    RETURN NEW;
END;
$$;

CREATE TRIGGER students_analytics_event_trg
    AFTER INSERT OR UPDATE ON public.students
    FOR EACH ROW EXECUTE FUNCTION public.capture_analytics_event();

CREATE TRIGGER student_curator_assignments_analytics_event_trg
    AFTER INSERT OR UPDATE ON public.student_curator_assignments
    FOR EACH ROW EXECUTE FUNCTION public.capture_analytics_event();

CREATE TRIGGER course_enrollments_analytics_event_trg
    AFTER INSERT OR UPDATE ON public.course_enrollments
    FOR EACH ROW EXECUTE FUNCTION public.capture_analytics_event();

CREATE TRIGGER lesson_enrollments_analytics_event_trg
    AFTER INSERT OR UPDATE ON public.lesson_enrollments
    FOR EACH ROW EXECUTE FUNCTION public.capture_analytics_event();

CREATE TRIGGER answer_attempts_analytics_event_trg
    AFTER INSERT OR UPDATE ON public.answer_attempts
    FOR EACH ROW EXECUTE FUNCTION public.capture_analytics_event();

CREATE TRIGGER answer_attempt_reviews_analytics_event_trg
    AFTER INSERT ON public.answer_attempt_reviews
    FOR EACH ROW EXECUTE FUNCTION public.capture_analytics_event();

CREATE TRIGGER conversation_messages_analytics_event_trg
    AFTER INSERT ON public.conversation_messages
    FOR EACH ROW EXECUTE FUNCTION public.capture_analytics_event();

-- The runtime role has no direct access to either the outbox or the inbox.
-- The system worker can lease/ack outbox rows and append deduplicated analytics.
REVOKE ALL ON TABLE public.integration_events_outbox FROM PUBLIC, bible_runtime, bible_system;
REVOKE ALL ON TABLE public.analytics_events FROM PUBLIC, bible_runtime, bible_system;

GRANT SELECT (
    id, event_type, aggregate_type, aggregate_id, payload,
    occurred_at, created_at, processed_at
) ON TABLE public.integration_events_outbox TO bible_system;
GRANT UPDATE (processed_at) ON TABLE public.integration_events_outbox TO bible_system;
GRANT SELECT, INSERT ON TABLE public.analytics_events TO bible_system;

REVOKE ALL ON FUNCTION public.append_integration_event(TEXT, TEXT, BIGINT, JSONB, TIMESTAMPTZ)
    FROM PUBLIC, bible_runtime, bible_system;
REVOKE ALL ON FUNCTION public.capture_analytics_event()
    FROM PUBLIC, bible_runtime, bible_system;
