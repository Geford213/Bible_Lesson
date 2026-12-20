DROP INDEX IF EXISTS public.courses_category_status_title_idx;

ALTER TABLE public.courses
    DROP CONSTRAINT IF EXISTS courses_category_fk,
    DROP COLUMN IF EXISTS category_id;

DROP TABLE IF EXISTS public.course_categories;
