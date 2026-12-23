# Embedded Scripture chapters

Optional offline Synodal chapter files may be placed at:

`synodal/<book_id>/<chapter_number>.json`

Each file must contain the same JSON shape as the legacy embedded chapter:
`book`, `chapter`, `translation`, and `verses` (with `number` and `text`).

No chapter text is bundled in this directory by default. Missing files are reported
as `domain.ErrChapterNotFound`; an offline fallback is never assigned external
provider metadata and must not be persisted as a fetched source chapter.
