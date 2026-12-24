-- Preserve the compatibility value before removing the Referrals override table.
UPDATE public.students
SET course_mode_policy = 'choice';

UPDATE public.students AS student
SET course_mode_policy = policy.course_mode_policy
FROM public.student_course_mode_policies AS policy
WHERE policy.student_id = student.id;

DROP TABLE public.student_course_mode_policies;
