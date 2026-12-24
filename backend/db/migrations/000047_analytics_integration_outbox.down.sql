DROP TRIGGER IF EXISTS conversation_messages_analytics_event_trg ON public.conversation_messages;
DROP TRIGGER IF EXISTS answer_attempt_reviews_analytics_event_trg ON public.answer_attempt_reviews;
DROP TRIGGER IF EXISTS answer_attempts_analytics_event_trg ON public.answer_attempts;
DROP TRIGGER IF EXISTS lesson_enrollments_analytics_event_trg ON public.lesson_enrollments;
DROP TRIGGER IF EXISTS course_enrollments_analytics_event_trg ON public.course_enrollments;
DROP TRIGGER IF EXISTS student_curator_assignments_analytics_event_trg ON public.student_curator_assignments;
DROP TRIGGER IF EXISTS students_analytics_event_trg ON public.students;

DROP FUNCTION IF EXISTS public.capture_analytics_event();
DROP FUNCTION IF EXISTS public.append_integration_event(TEXT, TEXT, BIGINT, JSONB, TIMESTAMPTZ);

DROP TABLE IF EXISTS public.analytics_events;
DROP TABLE IF EXISTS public.integration_events_outbox;
