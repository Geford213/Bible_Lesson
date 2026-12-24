-- Assertions after all migrations have been applied.
DO $$
DECLARE
    v_learner_id BIGINT;
    v_course_id BIGINT;
    v_lesson_id BIGINT;
    v_version_id BIGINT;
    v_question_id BIGINT;
    v_enrollment_id BIGINT;
    v_answer_id BIGINT;
    v_other_learner_id BIGINT;
    v_other_enrollment_id BIGINT;
    v_constraint_name TEXT;
    v_ambiguous_learner_id BIGINT;
    v_ambiguous_enrollment_count INTEGER;
    v_referral_staff_id BIGINT;
    v_shared_course_id BIGINT;
    v_shared_course_two_id BIGINT;
    v_shared_lesson_id BIGINT;
    v_shared_version_id BIGINT;
    v_shared_course_enrollment_id BIGINT;
    v_stored_course_id BIGINT;
BEGIN
    SELECT id INTO v_learner_id
    FROM students WHERE telegram_id = 880000000000001;
    IF v_learner_id IS NULL THEN
        RAISE EXCEPTION 'legacy learner was lost during migration';
    END IF;

    SELECT id INTO v_course_id
    FROM courses WHERE slug = 'migration-upgrade-course';
    IF v_course_id IS NULL THEN
        RAISE EXCEPTION 'legacy course was lost during migration';
    END IF;

    IF NOT EXISTS (
        SELECT 1
        FROM courses AS course
        JOIN course_categories AS category ON category.id = course.category_id
        WHERE course.id = v_course_id
          AND category.is_default = TRUE
          AND category.title = 'Основные курсы'
    ) THEN
        RAISE EXCEPTION 'legacy course was not assigned to the default course category';
    END IF;

    SELECT id, lesson_id, lesson_version_id, current_question_id
    INTO v_enrollment_id, v_lesson_id, v_version_id, v_question_id
    FROM lesson_enrollments
    WHERE student_id = v_learner_id AND mode = 'ai' AND status = 'in_progress';

    IF v_enrollment_id IS NULL OR v_version_id IS NULL OR v_question_id IS NULL THEN
        RAISE EXCEPTION 'legacy lesson enrollment or current question was lost';
    END IF;

    IF NOT EXISTS (
        SELECT 1
        FROM student_answers answer
        WHERE answer.enrollment_id = v_enrollment_id
          AND answer.lesson_version_id = v_version_id
          AND answer.question_id = v_question_id
          AND answer.answer_text = 'Saved before migration'
    ) THEN
        RAISE EXCEPTION 'saved learner answer was lost during migration';
    END IF;

    SELECT id INTO v_answer_id
    FROM student_answers
    WHERE enrollment_id = v_enrollment_id
      AND lesson_version_id = v_version_id
      AND question_id = v_question_id;

    INSERT INTO students (telegram_id, display_name)
    VALUES (880000000000003, 'Attempt ownership regression learner')
    RETURNING id INTO v_other_learner_id;

    INSERT INTO lesson_enrollments (student_id, lesson_id, lesson_version_id, mode)
    VALUES (v_other_learner_id, v_lesson_id, v_version_id, 'ai')
    RETURNING id INTO v_other_enrollment_id;

    -- The old independent foreign keys accepted this cross-enrollment link.
    -- The composite FK must reject it while allowing a matching attempt.
    BEGIN
        INSERT INTO answer_attempts (
            answer_id, enrollment_id, lesson_version_id, question_id
        ) VALUES (
            v_answer_id, v_other_enrollment_id, v_version_id, v_question_id
        );
        RAISE EXCEPTION 'answer attempt accepted an answer belonging to another enrollment';
    EXCEPTION WHEN foreign_key_violation THEN
        GET STACKED DIAGNOSTICS v_constraint_name = CONSTRAINT_NAME;
        IF v_constraint_name <> 'answer_attempts_answer_enrollment_fk' THEN
            RAISE;
        END IF;
    END;

    INSERT INTO answer_attempts (
        answer_id, enrollment_id, lesson_version_id, question_id
    ) VALUES (
        v_answer_id, v_enrollment_id, v_version_id, v_question_id
    );

    IF NOT EXISTS (
        SELECT 1
        FROM course_enrollments ce
        JOIN course_enrollment_lessons cel
          ON cel.course_enrollment_id = ce.id
        WHERE ce.student_id = v_learner_id
          AND ce.course_id = v_course_id
          AND ce.run_number = 1
          AND ce.mode = 'ai'
          AND ce.status = 'in_progress'
          AND cel.lesson_id = v_lesson_id
          AND cel.lesson_version_id = v_version_id
          AND cel.position = 1
    ) THEN
        RAISE EXCEPTION 'legacy learner progress was not backfilled into a frozen course run';
    END IF;

    IF NOT EXISTS (
        SELECT 1
        FROM lesson_enrollments le
        JOIN course_enrollments ce ON ce.id = le.course_enrollment_id
        WHERE le.id = v_enrollment_id
          AND ce.student_id = v_learner_id
          AND ce.course_id = v_course_id
          AND ce.mode = 'ai'
    ) THEN
        RAISE EXCEPTION 'legacy lesson enrollment was not linked to its migrated course run';
    END IF;

    SELECT id INTO v_shared_course_id
    FROM courses WHERE slug = 'migration-shared-course-one';
    SELECT id INTO v_shared_course_two_id
    FROM courses WHERE slug = 'migration-shared-course-two';
    SELECT lesson_id, id
    INTO v_shared_lesson_id, v_shared_version_id
    FROM lesson_versions WHERE title = 'Shared legacy lesson';

    IF v_shared_course_id IS NULL
       OR v_shared_course_two_id IS NULL
       OR v_shared_lesson_id IS NULL
       OR v_shared_version_id IS NULL THEN
        RAISE EXCEPTION 'shared-course migration fixture is incomplete';
    END IF;

    -- A lesson shared by two courses remains valid for a run of either course.
    -- Supplying the other course_id is deliberate: the trigger must derive it
    -- from the parent run rather than trusting caller-provided data.
    INSERT INTO course_enrollments (
        student_id, course_id, run_number, mode, status
    ) VALUES (
        v_other_learner_id, v_shared_course_id, 1, 'ai', 'cancelled'
    ) RETURNING id INTO v_shared_course_enrollment_id;

    INSERT INTO course_enrollment_lessons (
        course_enrollment_id, lesson_id, lesson_version_id, position, course_id
    ) VALUES (
        v_shared_course_enrollment_id, v_shared_lesson_id, v_shared_version_id,
        1, v_shared_course_two_id
    );

    SELECT course_id INTO v_stored_course_id
    FROM course_enrollment_lessons
    WHERE course_enrollment_id = v_shared_course_enrollment_id
      AND lesson_id = v_shared_lesson_id;

    IF v_stored_course_id <> v_shared_course_id THEN
        RAISE EXCEPTION 'snapshot course_id was not derived from its course enrollment';
    END IF;

    -- A lesson belonging only to another course must not enter this run.
    BEGIN
        INSERT INTO course_enrollment_lessons (
            course_enrollment_id, lesson_id, lesson_version_id, position
        ) VALUES (
            v_enrollment_id, v_shared_lesson_id, v_shared_version_id, 2
        );
        RAISE EXCEPTION 'course snapshot accepted a lesson outside its course curriculum';
    EXCEPTION WHEN foreign_key_violation THEN
        GET STACKED DIAGNOSTICS v_constraint_name = CONSTRAINT_NAME;
        IF v_constraint_name <> 'course_enrollment_lessons_course_lesson_fk' THEN
            RAISE;
        END IF;
    END;

    -- Later curriculum edits are allowed, while the historical run snapshot remains frozen.
    DELETE FROM course_lessons
    WHERE course_id = v_shared_course_id
      AND lesson_id = v_shared_lesson_id;

    IF EXISTS (
        SELECT 1
        FROM course_lessons
        WHERE course_id = v_shared_course_id
          AND lesson_id = v_shared_lesson_id
    ) THEN
        RAISE EXCEPTION 'course curriculum edit did not remove the lesson';
    END IF;

    IF NOT EXISTS (
        SELECT 1
        FROM course_enrollment_lessons
        WHERE course_enrollment_id = v_shared_course_enrollment_id
          AND course_id = v_shared_course_id
          AND lesson_id = v_shared_lesson_id
          AND lesson_version_id = v_shared_version_id
    ) THEN
        RAISE EXCEPTION 'historical course run snapshot changed after curriculum edit';
    END IF;

    SELECT id INTO v_ambiguous_learner_id
    FROM students WHERE telegram_id = 880000000000002;
    SELECT count(*) INTO v_ambiguous_enrollment_count
    FROM course_enrollments WHERE student_id = v_ambiguous_learner_id;
    IF v_ambiguous_enrollment_count <> 0 THEN
        RAISE EXCEPTION 'ambiguous legacy history was guessed into a course run';
    END IF;

    IF NOT EXISTS (
        SELECT 1
        FROM lesson_enrollments le
        WHERE le.student_id = v_ambiguous_learner_id
          AND le.course_enrollment_id IS NULL
          AND le.status = 'in_progress'
          AND le.current_question_id IS NOT NULL
    ) THEN
        RAISE EXCEPTION 'ambiguous legacy progress was not preserved as an unlinked legacy row';
    END IF;

    SELECT id INTO v_referral_staff_id
    FROM staff_accounts WHERE email = 'migration-upgrade-staff@example.test';
    IF v_referral_staff_id IS NULL OR NOT EXISTS (
        SELECT 1
        FROM staff_referral_codes
        WHERE staff_id = v_referral_staff_id
          AND legacy_code = 'c_' || repeat('A', 43)
          AND code ~ '^c_[0-9a-f]{62}$'
          AND length(code) = 64
          AND code <> 'c_' || v_referral_staff_id::TEXT
          AND curator_only_code ~ '^k_[0-9a-f]{62}$'
    ) THEN
        RAISE EXCEPTION 'legacy referral code was not transformed and preserved';
    END IF;

    IF to_regclass('public.bible_chapter_telegraph_jobs') IS NULL THEN
        RAISE EXCEPTION 'latest Telegram chapter preparation queue table is missing';
    END IF;

    INSERT INTO bible_chapter_telegraph_jobs (translation_code, book_id, chapter_number)
    VALUES ('synodal', 40, 1);
END $$;

-- PostgreSQL CHECK constraints must reject NULL ciphertexts, not treat them
-- as passing UNKNOWN expressions.
DO $$
DECLARE
    v_mfa_constraint_staff_id BIGINT;
    v_constraint_name TEXT;
BEGIN
    INSERT INTO staff_accounts (display_name, email)
    VALUES ('MFA constraint regression test', 'mfa-constraint-regression@example.test')
    RETURNING id INTO v_mfa_constraint_staff_id;

    BEGIN
        INSERT INTO staff_accounts (
            display_name, email, mfa_enabled, mfa_secret_ciphertext
        )
        VALUES (
            'Invalid MFA account', 'invalid-mfa-constraint-regression@example.test',
            TRUE, NULL
        );
        RAISE EXCEPTION 'enabled MFA account accepted a NULL TOTP ciphertext';
    EXCEPTION WHEN check_violation THEN
        GET STACKED DIAGNOSTICS v_constraint_name = CONSTRAINT_NAME;
        IF v_constraint_name <> 'staff_accounts_mfa_secret_not_null_chk' THEN
            RAISE;
        END IF;
    END;

    BEGIN
        INSERT INTO staff_mfa_challenges (
            token_hash, staff_id, challenge_type, pending_secret_ciphertext, expires_at
        )
        VALUES (
            decode(repeat('5a', 32), 'hex'),
            v_mfa_constraint_staff_id,
            'enroll',
            NULL,
            now() + INTERVAL '5 minutes'
        );
        RAISE EXCEPTION 'enrollment challenge accepted a NULL pending ciphertext';
    EXCEPTION WHEN check_violation THEN
        GET STACKED DIAGNOSTICS v_constraint_name = CONSTRAINT_NAME;
        IF v_constraint_name <> 'staff_mfa_enroll_secret_not_null_chk' THEN
            RAISE;
        END IF;
    END;

    DELETE FROM staff_accounts WHERE id = v_mfa_constraint_staff_id;
END $$;

-- Course lifecycle status and publication timestamp must stay consistent.
DO $$
DECLARE
    v_constraint_name TEXT;
BEGIN
    INSERT INTO courses (slug, title, status, published_at)
    VALUES ('migration-course-state-draft-valid', 'Draft course state check', 'draft', NULL);

    INSERT INTO courses (slug, title, status, published_at)
    VALUES ('migration-course-state-published-valid', 'Published course state check', 'published', now());

    INSERT INTO courses (slug, title, status, published_at)
    VALUES ('migration-course-state-archived-valid', 'Archived course state check', 'archived', now());

    -- Publishing a draft records the timestamp, and archiving preserves it.
    UPDATE courses
    SET status = 'published', published_at = now(), updated_at = now()
    WHERE slug = 'migration-course-state-draft-valid';

    UPDATE courses
    SET status = 'archived', updated_at = now()
    WHERE slug = 'migration-course-state-draft-valid';

    BEGIN
        INSERT INTO courses (slug, title, status, published_at)
        VALUES ('migration-course-state-published-invalid', 'Invalid published course', 'published', NULL);
        RAISE EXCEPTION 'published course accepted a NULL publication timestamp';
    EXCEPTION WHEN check_violation THEN
        GET STACKED DIAGNOSTICS v_constraint_name = CONSTRAINT_NAME;
        IF v_constraint_name <> 'courses_publication_timestamp_chk' THEN
            RAISE;
        END IF;
    END;

    BEGIN
        INSERT INTO courses (slug, title, status, published_at)
        VALUES ('migration-course-state-draft-invalid', 'Invalid draft course', 'draft', now());
        RAISE EXCEPTION 'draft course accepted a publication timestamp';
    EXCEPTION WHEN check_violation THEN
        GET STACKED DIAGNOSTICS v_constraint_name = CONSTRAINT_NAME;
        IF v_constraint_name <> 'courses_publication_timestamp_chk' THEN
            RAISE;
        END IF;
    END;

    BEGIN
        INSERT INTO courses (slug, title, status, published_at)
        VALUES ('migration-course-state-archived-invalid', 'Invalid archived course', 'archived', NULL);
        RAISE EXCEPTION 'archived course accepted a NULL publication timestamp';
    EXCEPTION WHEN check_violation THEN
        GET STACKED DIAGNOSTICS v_constraint_name = CONSTRAINT_NAME;
        IF v_constraint_name <> 'courses_publication_timestamp_chk' THEN
            RAISE;
        END IF;
    END;
END $$;

-- Unread-message repeat preferences default to hourly for legacy and new staff.
DO $$
DECLARE
    v_default TEXT;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = 'public'
          AND table_name = 'staff_notification_preferences'
          AND column_name = 'unread_message_interval_minutes'
    ) THEN
        RAISE EXCEPTION 'unread-message notification interval column is missing';
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = 'public'
          AND table_name = 'conversation_message_deliveries'
          AND column_name = 'last_notified_at'
    ) OR NOT EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = 'public'
          AND table_name = 'staff_event_notification_deliveries'
          AND column_name = 'last_notified_at'
    ) THEN
        RAISE EXCEPTION 'durable unread-reminder timestamps are missing';
    END IF;

    SELECT pg_get_expr(defaults.adbin, defaults.adrelid)
    INTO v_default
    FROM pg_attribute attributes
    JOIN pg_attrdef defaults
      ON defaults.adrelid = attributes.attrelid
     AND defaults.adnum = attributes.attnum
    WHERE attributes.attrelid = 'public.staff_notification_preferences'::regclass
      AND attributes.attname = 'unread_message_interval_minutes'
      AND NOT attributes.attisdropped;

    IF v_default IS DISTINCT FROM '60' THEN
        RAISE EXCEPTION 'unread-message interval default is %, expected 60', v_default;
    END IF;
END $$;

DO $$
DECLARE
    v_student_id BIGINT;
    v_rls_enabled BOOLEAN;
    v_rls_forced BOOLEAN;
BEGIN
    SELECT id INTO v_student_id
    FROM public.students
    WHERE telegram_id = 880000000000001;

    IF v_student_id IS NULL OR NOT EXISTS (
        SELECT 1
        FROM public.student_course_mode_policies
        WHERE student_id = v_student_id
          AND course_mode_policy = 'curator_only'
    ) THEN
        RAISE EXCEPTION 'Referrals policy override was not backfilled from the legacy student setting';
    END IF;

    SELECT relrowsecurity, relforcerowsecurity
    INTO v_rls_enabled, v_rls_forced
    FROM pg_class
    WHERE oid = 'public.student_course_mode_policies'::regclass;

    IF NOT COALESCE(v_rls_enabled, FALSE) OR NOT COALESCE(v_rls_forced, FALSE) THEN
        RAISE EXCEPTION 'Referrals policy table must have forced row-level security';
    END IF;
END $$;


-- Analytics owns a durable, least-privilege integration stream. A source
-- transaction appends its event, while only bible_system can consume it.
DO $$
DECLARE
    v_student_id BIGINT;
BEGIN
    IF to_regclass('public.integration_events_outbox') IS NULL
       OR to_regclass('public.analytics_events') IS NULL THEN
        RAISE EXCEPTION 'Analytics outbox or inbox table is missing';
    END IF;

    IF has_table_privilege('bible_runtime', 'public.integration_events_outbox', 'SELECT')
       OR has_column_privilege('bible_runtime', 'public.integration_events_outbox', 'id', 'SELECT')
       OR has_table_privilege('bible_runtime', 'public.integration_events_outbox', 'UPDATE')
       OR has_column_privilege('bible_runtime', 'public.integration_events_outbox', 'processed_at', 'UPDATE')
       OR has_table_privilege('bible_runtime', 'public.analytics_events', 'SELECT')
       OR has_table_privilege('bible_runtime', 'public.analytics_events', 'INSERT') THEN
        RAISE EXCEPTION 'bible_runtime has direct Analytics event access';
    END IF;

    IF NOT has_column_privilege('bible_system', 'public.integration_events_outbox', 'id', 'SELECT')
       OR NOT has_column_privilege('bible_system', 'public.integration_events_outbox', 'payload', 'SELECT')
       OR NOT has_column_privilege('bible_system', 'public.integration_events_outbox', 'processed_at', 'UPDATE')
       OR NOT has_table_privilege('bible_system', 'public.analytics_events', 'SELECT')
       OR NOT has_table_privilege('bible_system', 'public.analytics_events', 'INSERT') THEN
        RAISE EXCEPTION 'bible_system is missing its bounded Analytics worker grants';
    END IF;

    SELECT id INTO v_student_id
    FROM public.students
    WHERE telegram_id = 880000000000003;

    IF v_student_id IS NULL OR NOT EXISTS (
        SELECT 1
        FROM public.integration_events_outbox
        WHERE event_type = 'identity.student_registered'
          AND aggregate_type = 'student'
          AND aggregate_id = v_student_id
          AND payload ->> 'student_id' = v_student_id::TEXT
    ) THEN
        RAISE EXCEPTION 'student registration did not append an Analytics integration event';
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_trigger
        WHERE tgrelid = 'public.answer_attempt_reviews'::regclass
          AND tgname = 'answer_attempt_reviews_analytics_event_trg'
          AND NOT tgisinternal
    ) OR NOT EXISTS (
        SELECT 1 FROM pg_trigger
        WHERE tgrelid = 'public.conversation_messages'::regclass
          AND tgname = 'conversation_messages_analytics_event_trg'
          AND NOT tgisinternal
    ) THEN
        RAISE EXCEPTION 'Analytics review or conversation event trigger is missing';
    END IF;
END $$;
