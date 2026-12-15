-- Give the backend only the DML operations used by the current application.
-- Future migrations receive no implicit rights (see 001_roles.sql) and must
-- grant the smallest required set explicitly.
GRANT SELECT, INSERT, UPDATE
    ON ALL TABLES IN SCHEMA public TO bible_runtime;
REVOKE SELECT
    ON ALL SEQUENCES IN SCHEMA public FROM bible_runtime;
GRANT USAGE
    ON ALL SEQUENCES IN SCHEMA public TO bible_runtime;

-- The migration ledger is owned and used exclusively by bible_migrator.
REVOKE ALL PRIVILEGES
    ON TABLE public.schema_migrations FROM bible_runtime, PUBLIC CASCADE;

-- DELETE is not a routine backend privilege. Keep it only for repository
-- operations that explicitly replace/remove child data, MFA tokens or link tokens.
REVOKE DELETE
    ON ALL TABLES IN SCHEMA public FROM bible_runtime;
GRANT DELETE ON TABLE
    public.question_options,
    public.question_criteria,
    public.question_common_mistakes,
    public.question_bible_passages,
    public.bible_passages,
    public.student_answer_options,
    public.staff_mfa_challenges,
    public.staff_mfa_recovery_codes,
    public.staff_telegram_link_tokens
TO bible_runtime;

-- Role definitions are migration-managed constants. Runtime only reads them.
REVOKE INSERT, UPDATE, DELETE
    ON TABLE public.staff_roles FROM bible_runtime;

-- Audit history is append-only; recovery codes and answer option links are
-- replaced/deleted, never updated in place.
REVOKE UPDATE, DELETE
    ON TABLE public.audit_events FROM bible_runtime;
REVOKE UPDATE
    ON TABLE public.staff_mfa_recovery_codes, public.student_answer_options
FROM bible_runtime;
