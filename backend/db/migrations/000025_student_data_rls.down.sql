ALTER TABLE IF EXISTS public.conversation_response_waits NO FORCE ROW LEVEL SECURITY;
ALTER TABLE IF EXISTS public.conversation_response_waits DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.conversation_response_waits;

ALTER TABLE IF EXISTS public.conversation_message_deliveries NO FORCE ROW LEVEL SECURITY;
ALTER TABLE IF EXISTS public.conversation_message_deliveries DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.conversation_message_deliveries;

ALTER TABLE IF EXISTS public.conversation_message_reads NO FORCE ROW LEVEL SECURITY;
ALTER TABLE IF EXISTS public.conversation_message_reads DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.conversation_message_reads;

ALTER TABLE IF EXISTS public.conversation_messages NO FORCE ROW LEVEL SECURITY;
ALTER TABLE IF EXISTS public.conversation_messages DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.conversation_messages;

ALTER TABLE IF EXISTS public.conversation_participants NO FORCE ROW LEVEL SECURITY;
ALTER TABLE IF EXISTS public.conversation_participants DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.conversation_participants;

ALTER TABLE IF EXISTS public.conversations NO FORCE ROW LEVEL SECURITY;
ALTER TABLE IF EXISTS public.conversations DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.conversations;

ALTER TABLE IF EXISTS public.answer_attempt_reviews NO FORCE ROW LEVEL SECURITY;
ALTER TABLE IF EXISTS public.answer_attempt_reviews DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.answer_attempt_reviews;

ALTER TABLE IF EXISTS public.answer_attempt_options NO FORCE ROW LEVEL SECURITY;
ALTER TABLE IF EXISTS public.answer_attempt_options DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.answer_attempt_options;

ALTER TABLE IF EXISTS public.answer_attempts NO FORCE ROW LEVEL SECURITY;
ALTER TABLE IF EXISTS public.answer_attempts DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.answer_attempts;

ALTER TABLE IF EXISTS public.student_answer_options NO FORCE ROW LEVEL SECURITY;
ALTER TABLE IF EXISTS public.student_answer_options DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.student_answer_options;

ALTER TABLE IF EXISTS public.student_answers NO FORCE ROW LEVEL SECURITY;
ALTER TABLE IF EXISTS public.student_answers DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.student_answers;

ALTER TABLE IF EXISTS public.lesson_enrollments NO FORCE ROW LEVEL SECURITY;
ALTER TABLE IF EXISTS public.lesson_enrollments DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.lesson_enrollments;

ALTER TABLE IF EXISTS public.course_enrollment_lessons NO FORCE ROW LEVEL SECURITY;
ALTER TABLE IF EXISTS public.course_enrollment_lessons DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.course_enrollment_lessons;

ALTER TABLE IF EXISTS public.course_enrollments NO FORCE ROW LEVEL SECURITY;
ALTER TABLE IF EXISTS public.course_enrollments DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.course_enrollments;

ALTER TABLE IF EXISTS public.student_chat_modes NO FORCE ROW LEVEL SECURITY;
ALTER TABLE IF EXISTS public.student_chat_modes DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.student_chat_modes;

ALTER TABLE IF EXISTS public.student_curator_assignments NO FORCE ROW LEVEL SECURITY;
ALTER TABLE IF EXISTS public.student_curator_assignments DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.student_curator_assignments;

ALTER TABLE IF EXISTS public.students NO FORCE ROW LEVEL SECURITY;
ALTER TABLE IF EXISTS public.students DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS app_student_owner_scope ON public.students;

DROP FUNCTION IF EXISTS public.app_rls_can_access_student(BIGINT, BIGINT);
