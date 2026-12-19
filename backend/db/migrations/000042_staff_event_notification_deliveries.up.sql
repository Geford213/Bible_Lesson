CREATE TABLE public.staff_event_notification_deliveries (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    event_type TEXT NOT NULL
        CHECK (event_type IN ('student_lesson_completed', 'student_message_received')),
    student_id BIGINT NOT NULL REFERENCES public.students(id) ON DELETE RESTRICT,
    lesson_enrollment_id BIGINT REFERENCES public.lesson_enrollments(id) ON DELETE RESTRICT,
    conversation_id BIGINT REFERENCES public.conversations(id) ON DELETE RESTRICT,
    message_id BIGINT REFERENCES public.conversation_messages(id) ON DELETE RESTRICT,
    recipient_staff_id BIGINT NOT NULL REFERENCES public.staff_accounts(id) ON DELETE RESTRICT,
    delivery_status TEXT NOT NULL DEFAULT 'pending'
        CHECK (delivery_status IN ('pending', 'processing', 'retry', 'sent', 'failed', 'cancelled')),
    attempt_count INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    locked_at TIMESTAMPTZ,
    sent_at TIMESTAMPTZ,
    last_error_code TEXT,
    last_error_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT staff_event_notification_target_chk CHECK (
        (event_type = 'student_lesson_completed'
            AND lesson_enrollment_id IS NOT NULL
            AND conversation_id IS NULL
            AND message_id IS NULL)
        OR
        (event_type = 'student_message_received'
            AND lesson_enrollment_id IS NULL
            AND conversation_id IS NOT NULL
            AND message_id IS NOT NULL)
    ),
    CONSTRAINT staff_event_notification_sent_chk CHECK (
        (delivery_status = 'sent' AND sent_at IS NOT NULL)
        OR (delivery_status <> 'sent' AND sent_at IS NULL)
    )
);

CREATE UNIQUE INDEX staff_event_notification_lesson_recipient_uq
    ON public.staff_event_notification_deliveries (lesson_enrollment_id, recipient_staff_id)
    WHERE event_type = 'student_lesson_completed';

CREATE UNIQUE INDEX staff_event_notification_message_recipient_uq
    ON public.staff_event_notification_deliveries (message_id, recipient_staff_id)
    WHERE event_type = 'student_message_received';

CREATE INDEX staff_event_notification_due_idx
    ON public.staff_event_notification_deliveries (next_attempt_at, id)
    WHERE delivery_status IN ('pending', 'retry');

CREATE INDEX staff_event_notification_lease_idx
    ON public.staff_event_notification_deliveries (locked_at, id)
    WHERE delivery_status = 'processing';

ALTER TABLE public.staff_event_notification_deliveries ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.staff_event_notification_deliveries FORCE ROW LEVEL SECURITY;

CREATE POLICY app_student_owner_scope
    ON public.staff_event_notification_deliveries
    USING (public.app_rls_can_access_student(student_id))
    WITH CHECK (public.app_rls_can_access_student(student_id));

REVOKE ALL PRIVILEGES ON TABLE public.staff_event_notification_deliveries FROM PUBLIC, bible_runtime, bible_system;
GRANT INSERT ON TABLE public.staff_event_notification_deliveries TO bible_runtime;
GRANT USAGE ON SEQUENCE public.staff_event_notification_deliveries_id_seq TO bible_runtime;
GRANT SELECT, UPDATE ON TABLE public.staff_event_notification_deliveries TO bible_system;
GRANT USAGE, SELECT ON SEQUENCE public.staff_event_notification_deliveries_id_seq TO bible_system;
