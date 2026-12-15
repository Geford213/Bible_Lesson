-- Defense in depth for learner-owned records. The API still performs
-- explicit ownership checks; RLS ensures a query executed in a student-scoped
-- transaction cannot accidentally read or change another student's rows.

CREATE OR REPLACE FUNCTION public.app_rls_can_access_student(
    p_student_id BIGINT,
    p_telegram_id BIGINT DEFAULT NULL
) RETURNS BOOLEAN
LANGUAGE SQL
STABLE
PARALLEL SAFE
AS $$
    SELECT current_user <> 'bible_runtime'
        OR COALESCE(current_setting('app.rls_system_access', true) = 'on', FALSE)
        OR p_student_id = NULLIF(current_setting('app.rls_student_id', true), '')::BIGINT
        OR (
            p_telegram_id IS NOT NULL
            AND p_telegram_id = NULLIF(current_setting('app.rls_telegram_id', true), '')::BIGINT
        )
$$;

ALTER TABLE public.students ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.students FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.students;
CREATE POLICY app_student_owner_scope ON public.students
    USING (public.app_rls_can_access_student(id, telegram_id))
    WITH CHECK (public.app_rls_can_access_student(id, telegram_id));

ALTER TABLE public.student_curator_assignments ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.student_curator_assignments FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.student_curator_assignments;
CREATE POLICY app_student_owner_scope ON public.student_curator_assignments
    USING (public.app_rls_can_access_student(student_id))
    WITH CHECK (public.app_rls_can_access_student(student_id));

ALTER TABLE public.student_chat_modes ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.student_chat_modes FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.student_chat_modes;
CREATE POLICY app_student_owner_scope ON public.student_chat_modes
    USING (public.app_rls_can_access_student(student_id))
    WITH CHECK (public.app_rls_can_access_student(student_id));

ALTER TABLE public.course_enrollments ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.course_enrollments FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.course_enrollments;
CREATE POLICY app_student_owner_scope ON public.course_enrollments
    USING (public.app_rls_can_access_student(student_id))
    WITH CHECK (public.app_rls_can_access_student(student_id));

ALTER TABLE public.course_enrollment_lessons ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.course_enrollment_lessons FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.course_enrollment_lessons;
CREATE POLICY app_student_owner_scope ON public.course_enrollment_lessons
    USING (EXISTS (
        SELECT 1 FROM public.course_enrollments ce
        WHERE ce.id = course_enrollment_id
          AND public.app_rls_can_access_student(ce.student_id)
    ))
    WITH CHECK (EXISTS (
        SELECT 1 FROM public.course_enrollments ce
        WHERE ce.id = course_enrollment_id
          AND public.app_rls_can_access_student(ce.student_id)
    ));

ALTER TABLE public.lesson_enrollments ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.lesson_enrollments FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.lesson_enrollments;
CREATE POLICY app_student_owner_scope ON public.lesson_enrollments
    USING (public.app_rls_can_access_student(student_id))
    WITH CHECK (public.app_rls_can_access_student(student_id));

ALTER TABLE public.student_answers ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.student_answers FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.student_answers;
CREATE POLICY app_student_owner_scope ON public.student_answers
    USING (EXISTS (
        SELECT 1 FROM public.lesson_enrollments le
        WHERE le.id = enrollment_id
          AND le.lesson_version_id = student_answers.lesson_version_id
          AND public.app_rls_can_access_student(le.student_id)
    ))
    WITH CHECK (EXISTS (
        SELECT 1 FROM public.lesson_enrollments le
        WHERE le.id = enrollment_id
          AND le.lesson_version_id = student_answers.lesson_version_id
          AND public.app_rls_can_access_student(le.student_id)
    ));

ALTER TABLE public.student_answer_options ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.student_answer_options FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.student_answer_options;
CREATE POLICY app_student_owner_scope ON public.student_answer_options
    USING (EXISTS (
        SELECT 1 FROM public.student_answers sa
        WHERE sa.id = answer_id AND sa.question_id = student_answer_options.question_id
    ))
    WITH CHECK (EXISTS (
        SELECT 1 FROM public.student_answers sa
        WHERE sa.id = answer_id AND sa.question_id = student_answer_options.question_id
    ));

ALTER TABLE public.answer_attempts ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.answer_attempts FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.answer_attempts;
CREATE POLICY app_student_owner_scope ON public.answer_attempts
    USING (EXISTS (
        SELECT 1 FROM public.lesson_enrollments le
        WHERE le.id = enrollment_id
          AND le.lesson_version_id = answer_attempts.lesson_version_id
          AND public.app_rls_can_access_student(le.student_id)
    ))
    WITH CHECK (EXISTS (
        SELECT 1 FROM public.lesson_enrollments le
        WHERE le.id = enrollment_id
          AND le.lesson_version_id = answer_attempts.lesson_version_id
          AND public.app_rls_can_access_student(le.student_id)
    ));

ALTER TABLE public.answer_attempt_options ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.answer_attempt_options FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.answer_attempt_options;
CREATE POLICY app_student_owner_scope ON public.answer_attempt_options
    USING (EXISTS (
        SELECT 1 FROM public.answer_attempts aa
        WHERE aa.id = attempt_id AND aa.question_id = answer_attempt_options.question_id
    ))
    WITH CHECK (EXISTS (
        SELECT 1 FROM public.answer_attempts aa
        WHERE aa.id = attempt_id AND aa.question_id = answer_attempt_options.question_id
    ));

ALTER TABLE public.answer_attempt_reviews ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.answer_attempt_reviews FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.answer_attempt_reviews;
CREATE POLICY app_student_owner_scope ON public.answer_attempt_reviews
    USING (EXISTS (
        SELECT 1 FROM public.answer_attempts aa
        WHERE aa.id = answer_attempt_id
    ))
    WITH CHECK (EXISTS (
        SELECT 1 FROM public.answer_attempts aa
        WHERE aa.id = answer_attempt_id
    ));

ALTER TABLE public.conversations ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.conversations FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.conversations;
CREATE POLICY app_student_owner_scope ON public.conversations
    USING (public.app_rls_can_access_student(student_id))
    WITH CHECK (public.app_rls_can_access_student(student_id));

ALTER TABLE public.conversation_participants ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.conversation_participants FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.conversation_participants;
CREATE POLICY app_student_owner_scope ON public.conversation_participants
    USING (EXISTS (
        SELECT 1 FROM public.conversations c
        WHERE c.id = conversation_id
          AND public.app_rls_can_access_student(c.student_id)
    ))
    WITH CHECK (EXISTS (
        SELECT 1 FROM public.conversations c
        WHERE c.id = conversation_id
          AND public.app_rls_can_access_student(c.student_id)
    ));

ALTER TABLE public.conversation_messages ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.conversation_messages FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.conversation_messages;
CREATE POLICY app_student_owner_scope ON public.conversation_messages
    USING (EXISTS (
        SELECT 1 FROM public.conversations c
        WHERE c.id = conversation_id
          AND public.app_rls_can_access_student(c.student_id)
    ))
    WITH CHECK (EXISTS (
        SELECT 1 FROM public.conversations c
        WHERE c.id = conversation_id
          AND public.app_rls_can_access_student(c.student_id)
    ));

ALTER TABLE public.conversation_message_reads ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.conversation_message_reads FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.conversation_message_reads;
CREATE POLICY app_student_owner_scope ON public.conversation_message_reads
    USING (EXISTS (
        SELECT 1 FROM public.conversation_messages message
        JOIN public.conversations c ON c.id = message.conversation_id
        WHERE message.id = message_id
          AND public.app_rls_can_access_student(c.student_id)
    ))
    WITH CHECK (EXISTS (
        SELECT 1 FROM public.conversation_messages message
        JOIN public.conversations c ON c.id = message.conversation_id
        WHERE message.id = message_id
          AND public.app_rls_can_access_student(c.student_id)
    ));

ALTER TABLE public.conversation_message_deliveries ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.conversation_message_deliveries FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.conversation_message_deliveries;
CREATE POLICY app_student_owner_scope ON public.conversation_message_deliveries
    USING (EXISTS (
        SELECT 1 FROM public.conversation_messages message
        JOIN public.conversations c ON c.id = message.conversation_id
        WHERE message.id = message_id
          AND public.app_rls_can_access_student(c.student_id)
    ))
    WITH CHECK (EXISTS (
        SELECT 1 FROM public.conversation_messages message
        JOIN public.conversations c ON c.id = message.conversation_id
        WHERE message.id = message_id
          AND public.app_rls_can_access_student(c.student_id)
    ));

ALTER TABLE public.conversation_response_waits ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.conversation_response_waits FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.conversation_response_waits;
CREATE POLICY app_student_owner_scope ON public.conversation_response_waits
    USING (EXISTS (
        SELECT 1 FROM public.conversations c
        WHERE c.id = conversation_id
          AND public.app_rls_can_access_student(c.student_id)
    ))
    WITH CHECK (EXISTS (
        SELECT 1 FROM public.conversations c
        WHERE c.id = conversation_id
          AND public.app_rls_can_access_student(c.student_id)
    ));

GRANT EXECUTE ON FUNCTION public.app_rls_can_access_student(BIGINT, BIGINT) TO bible_runtime;
