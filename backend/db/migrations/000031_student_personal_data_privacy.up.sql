-- Student erasure is exposed only through an RLS-scoped repository transaction.
-- These DELETE grants are intentionally limited to student-owned records. The
-- FORCE ROW LEVEL SECURITY policies from migration 000025 still restrict each
-- statement to the authenticated student's id.
GRANT DELETE ON TABLE
    public.students,
    public.student_chat_modes,
    public.student_curator_assignments,
    public.course_enrollments,
    public.course_enrollment_lessons,
    public.lesson_enrollments,
    public.student_answers,
    public.student_answer_options,
    public.answer_attempts,
    public.answer_attempt_options,
    public.answer_attempt_reviews,
    public.conversations,
    public.conversation_participants,
    public.conversation_messages,
    public.conversation_message_reads,
    public.conversation_message_deliveries,
    public.conversation_response_waits
TO bible_runtime;

DO $$
BEGIN
    IF NOT has_table_privilege('bible_runtime', 'public.students', 'DELETE')
       OR NOT has_table_privilege('bible_runtime', 'public.student_chat_modes', 'DELETE')
       OR NOT has_table_privilege('bible_runtime', 'public.student_curator_assignments', 'DELETE')
       OR NOT has_table_privilege('bible_runtime', 'public.course_enrollments', 'DELETE')
       OR NOT has_table_privilege('bible_runtime', 'public.course_enrollment_lessons', 'DELETE')
       OR NOT has_table_privilege('bible_runtime', 'public.lesson_enrollments', 'DELETE')
       OR NOT has_table_privilege('bible_runtime', 'public.student_answers', 'DELETE')
       OR NOT has_table_privilege('bible_runtime', 'public.student_answer_options', 'DELETE')
       OR NOT has_table_privilege('bible_runtime', 'public.answer_attempts', 'DELETE')
       OR NOT has_table_privilege('bible_runtime', 'public.answer_attempt_options', 'DELETE')
       OR NOT has_table_privilege('bible_runtime', 'public.answer_attempt_reviews', 'DELETE')
       OR NOT has_table_privilege('bible_runtime', 'public.conversations', 'DELETE')
       OR NOT has_table_privilege('bible_runtime', 'public.conversation_participants', 'DELETE')
       OR NOT has_table_privilege('bible_runtime', 'public.conversation_messages', 'DELETE')
       OR NOT has_table_privilege('bible_runtime', 'public.conversation_message_reads', 'DELETE')
       OR NOT has_table_privilege('bible_runtime', 'public.conversation_message_deliveries', 'DELETE')
       OR NOT has_table_privilege('bible_runtime', 'public.conversation_response_waits', 'DELETE') THEN
        RAISE EXCEPTION 'bible_runtime is missing a required student data erasure privilege';
    END IF;
END
$$;
