-- Referrals owns the explicit non-default override for future course runs.
-- Missing rows mean "choice". The old students column remains a compatibility
-- mirror until legacy Learning persistence is removed.
CREATE TABLE public.student_course_mode_policies (
    student_id BIGINT PRIMARY KEY
        REFERENCES public.students(id) ON DELETE CASCADE,
    course_mode_policy TEXT NOT NULL DEFAULT 'curator_only',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT student_course_mode_policies_value_chk
        CHECK (course_mode_policy = 'curator_only')
);

COMMENT ON TABLE public.student_course_mode_policies IS
    'Referrals-owned sparse overrides for future course runs; no row means choice.';

INSERT INTO public.student_course_mode_policies (student_id, course_mode_policy)
SELECT id, 'curator_only'
FROM public.students
WHERE course_mode_policy = 'curator_only';

ALTER TABLE public.student_course_mode_policies ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.student_course_mode_policies FORCE ROW LEVEL SECURITY;

CREATE POLICY app_student_owner_scope
    ON public.student_course_mode_policies
    USING (public.app_rls_can_access_student(student_id))
    WITH CHECK (public.app_rls_can_access_student(student_id));

REVOKE ALL PRIVILEGES
    ON TABLE public.student_course_mode_policies
    FROM PUBLIC, bible_runtime, bible_system;

GRANT SELECT
    ON TABLE public.student_course_mode_policies
    TO bible_runtime;

GRANT SELECT, INSERT, UPDATE, DELETE
    ON TABLE public.student_course_mode_policies
    TO bible_system;
