REVOKE DELETE ON TABLE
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
FROM bible_runtime;
