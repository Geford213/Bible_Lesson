CREATE TABLE public.course_categories (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    title TEXT NOT NULL CHECK (length(btrim(title)) BETWEEN 1 AND 120),
    sort_order INTEGER NOT NULL CHECK (sort_order > 0),
    is_default BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX course_categories_title_lower_uq
    ON public.course_categories (lower(btrim(title)));
CREATE UNIQUE INDEX course_categories_single_default_uq
    ON public.course_categories (is_default)
    WHERE is_default = TRUE;

INSERT INTO public.course_categories (title, sort_order, is_default)
VALUES ('Основные курсы', 1, TRUE);

ALTER TABLE public.courses
    ADD COLUMN category_id BIGINT;

UPDATE public.courses
SET category_id = (SELECT id FROM public.course_categories WHERE is_default = TRUE);

ALTER TABLE public.courses
    ALTER COLUMN category_id SET NOT NULL,
    ALTER COLUMN category_id SET DEFAULT 1,
    ADD CONSTRAINT courses_category_fk
        FOREIGN KEY (category_id) REFERENCES public.course_categories(id) ON DELETE RESTRICT;

CREATE INDEX courses_category_status_title_idx
    ON public.courses (category_id, status, title);

-- New tables created after the least-privilege baseline receive no implicit rights.
GRANT SELECT, INSERT, UPDATE
    ON TABLE public.course_categories TO bible_runtime;
GRANT USAGE
    ON SEQUENCE public.course_categories_id_seq TO bible_runtime;
