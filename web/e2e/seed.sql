\set ON_ERROR_STOP on
BEGIN;

-- Synthetic Telegram users only. These IDs are reserved for this disposable E2E database.
INSERT INTO students (telegram_id, display_name, telegram_username)
VALUES (900000001, 'Student A', 'playwright_student_a')
RETURNING id AS student_a_id \gset

INSERT INTO students (telegram_id, display_name, telegram_username)
VALUES (900000002, 'Student B', 'playwright_student_b')
RETURNING id AS student_b_id \gset

INSERT INTO courses (slug, title, description, status, published_at)
VALUES ('playwright-student-a-course', 'E2E Course A', 'Synthetic private progress fixture for Student A.', 'published', now())
RETURNING id AS course_a_id \gset

INSERT INTO courses (slug, title, description, status, published_at)
VALUES ('playwright-student-b-course', 'E2E Course B', 'Synthetic private progress fixture for Student B.', 'published', now())
RETURNING id AS course_b_id \gset

INSERT INTO courses (slug, title, description, status, published_at)
VALUES ('playwright-student-b-completed-course', 'E2E Student B Completed Course', 'Synthetic completed-course result owned by Student B.', 'published', now())
RETURNING id AS course_b_completed_id \gset

INSERT INTO lessons DEFAULT VALUES RETURNING id AS lesson_a_id \gset
INSERT INTO lessons DEFAULT VALUES RETURNING id AS lesson_b_id \gset
INSERT INTO lessons DEFAULT VALUES RETURNING id AS lesson_b_completed_id \gset

INSERT INTO lesson_versions (lesson_id, version_number, title, description, status, published_at)
VALUES (:'lesson_a_id', 1, 'E2E Lesson A', 'Lesson belonging only to Student A course.', 'published', now())
RETURNING id AS version_a_id \gset

INSERT INTO lesson_versions (lesson_id, version_number, title, description, status, published_at)
VALUES (:'lesson_b_id', 1, 'E2E Lesson B', 'Lesson belonging only to Student B course.', 'published', now())
RETURNING id AS version_b_id \gset

INSERT INTO lesson_versions (lesson_id, version_number, title, description, status, published_at)
VALUES (:'lesson_b_completed_id', 1, 'E2E Completed Lesson B', 'Completed lesson belonging only to Student B.', 'published', now())
RETURNING id AS version_b_completed_id \gset

INSERT INTO lesson_questions (lesson_version_id, question_number, prompt, expected_answer, answer_type)
VALUES (:'version_a_id', 1, 'Student A private fixture question', 'A fixture answer', 'text')
RETURNING id AS question_a_id \gset

INSERT INTO lesson_questions (lesson_version_id, question_number, prompt, expected_answer, answer_type)
VALUES (:'version_b_id', 1, 'Student B private fixture question', 'B fixture answer', 'text')
RETURNING id AS question_b_id \gset

INSERT INTO lesson_questions (lesson_version_id, question_number, prompt, expected_answer, answer_type)
VALUES (:'version_b_completed_id', 1, 'Student B completed fixture question', 'Completed fixture answer', 'text')
RETURNING id AS question_b_completed_id \gset

INSERT INTO course_lessons (course_id, lesson_id, position) VALUES (:'course_a_id', :'lesson_a_id', 1);
INSERT INTO course_lessons (course_id, lesson_id, position) VALUES (:'course_b_id', :'lesson_b_id', 1);
INSERT INTO course_lessons (course_id, lesson_id, position) VALUES (:'course_b_completed_id', :'lesson_b_completed_id', 1);

INSERT INTO course_enrollments (student_id, course_id, run_number, mode, status, started_at)
VALUES (:'student_a_id', :'course_a_id', 1, 'ai', 'in_progress', now())
RETURNING id AS course_run_a_id \gset

INSERT INTO course_enrollments (student_id, course_id, run_number, mode, status, started_at)
VALUES (:'student_b_id', :'course_b_id', 1, 'ai', 'in_progress', now())
RETURNING id AS course_run_b_id \gset

INSERT INTO course_enrollments (student_id, course_id, run_number, mode, status, started_at, completed_at)
VALUES (:'student_b_id', :'course_b_completed_id', 1, 'ai', 'completed', now() - interval '1 day', now())
RETURNING id AS course_run_b_completed_id \gset

INSERT INTO course_enrollment_lessons (course_enrollment_id, lesson_id, lesson_version_id, position)
VALUES (:'course_run_a_id', :'lesson_a_id', :'version_a_id', 1);
INSERT INTO course_enrollment_lessons (course_enrollment_id, lesson_id, lesson_version_id, position)
VALUES (:'course_run_b_id', :'lesson_b_id', :'version_b_id', 1);
INSERT INTO course_enrollment_lessons (course_enrollment_id, lesson_id, lesson_version_id, position)
VALUES (:'course_run_b_completed_id', :'lesson_b_completed_id', :'version_b_completed_id', 1);

INSERT INTO lesson_enrollments (
    student_id, lesson_id, lesson_version_id, mode, current_question_id,
    status, started_at, course_enrollment_id, last_activity_at
)
VALUES (
    :'student_a_id', :'lesson_a_id', :'version_a_id', 'ai', :'question_a_id',
    'in_progress', now(), :'course_run_a_id', now()
)
RETURNING id AS lesson_enrollment_a_id \gset

INSERT INTO lesson_enrollments (
    student_id, lesson_id, lesson_version_id, mode, current_question_id,
    status, started_at, course_enrollment_id, last_activity_at
)
VALUES (
    :'student_b_id', :'lesson_b_id', :'version_b_id', 'ai', :'question_b_id',
    'in_progress', now(), :'course_run_b_id', now()
)
RETURNING id AS lesson_enrollment_b_id \gset

INSERT INTO lesson_enrollments (
    student_id, lesson_id, lesson_version_id, mode, current_question_id,
    status, started_at, completed_at, course_enrollment_id, last_activity_at
)
VALUES (
    :'student_b_id', :'lesson_b_completed_id', :'version_b_completed_id', 'ai', :'question_b_completed_id',
    'completed', now() - interval '1 day', now(), :'course_run_b_completed_id', now()
)
RETURNING id AS lesson_enrollment_b_completed_id \gset

INSERT INTO student_answers (enrollment_id, lesson_version_id, question_id, answer_text)
VALUES (:'lesson_enrollment_a_id', :'version_a_id', :'question_a_id', 'E2E_PRIVATE_ANSWER_A_4b91');

INSERT INTO student_answers (enrollment_id, lesson_version_id, question_id, answer_text)
VALUES (:'lesson_enrollment_b_id', :'version_b_id', :'question_b_id', 'E2E_PRIVATE_ANSWER_B_7d2c');

INSERT INTO student_answers (enrollment_id, lesson_version_id, question_id, answer_text)
VALUES (:'lesson_enrollment_b_completed_id', :'version_b_completed_id', :'question_b_completed_id', 'E2E_COMPLETED_RESULT_B_91ac');

INSERT INTO answer_attempts (
    answer_id, enrollment_id, lesson_version_id, question_id, idempotency_key,
    submitted_answer_text, processing_status, evaluation_result, explanation,
    provider, model, completed_at
)
SELECT answer.id, answer.enrollment_id, answer.lesson_version_id, answer.question_id,
       '00000000-0000-4000-8000-000000000001'::uuid,
       answer.answer_text, 'completed', 'correct', 'Synthetic E2E fixture result.',
       'e2e-fixture', 'deterministic', now()
FROM student_answers answer
WHERE answer.enrollment_id = :'lesson_enrollment_a_id';

INSERT INTO answer_attempts (
    answer_id, enrollment_id, lesson_version_id, question_id, idempotency_key,
    submitted_answer_text, processing_status, evaluation_result, explanation,
    provider, model, completed_at
)
SELECT answer.id, answer.enrollment_id, answer.lesson_version_id, answer.question_id,
       '00000000-0000-4000-8000-000000000002'::uuid,
       answer.answer_text, 'completed', 'correct', 'Synthetic E2E fixture result.',
       'e2e-fixture', 'deterministic', now()
FROM student_answers answer
WHERE answer.enrollment_id = :'lesson_enrollment_b_id';

INSERT INTO answer_attempts (
    answer_id, enrollment_id, lesson_version_id, question_id, idempotency_key,
    submitted_answer_text, processing_status, evaluation_result, explanation,
    provider, model, completed_at
)
SELECT answer.id, answer.enrollment_id, answer.lesson_version_id, answer.question_id,
       '00000000-0000-4000-8000-000000000003'::uuid,
       answer.answer_text, 'completed', 'correct', 'Synthetic completed-course result for Student B.',
       'e2e-fixture', 'deterministic', now()
FROM student_answers answer
WHERE answer.enrollment_id = :'lesson_enrollment_b_completed_id';

INSERT INTO conversations (student_id, status)
VALUES (:'student_a_id', 'active')
RETURNING id AS conversation_a_id \gset

INSERT INTO conversation_participants (conversation_id, student_id)
VALUES (:'conversation_a_id', :'student_a_id')
RETURNING id AS participant_a_id \gset

INSERT INTO conversation_messages (conversation_id, sender_participant_id, message_type, body_text)
VALUES (:'conversation_a_id', :'participant_a_id', 'text', 'E2E_PRIVATE_CHAT_A_8e31');

INSERT INTO conversations (student_id, status)
VALUES (:'student_b_id', 'active')
RETURNING id AS conversation_b_id \gset

INSERT INTO conversation_participants (conversation_id, student_id)
VALUES (:'conversation_b_id', :'student_b_id')
RETURNING id AS participant_b_id \gset

INSERT INTO conversation_messages (conversation_id, sender_participant_id, message_type, body_text)
VALUES (:'conversation_b_id', :'participant_b_id', 'text', 'E2E_PRIVATE_CHAT_B_2f74');

COMMIT;
