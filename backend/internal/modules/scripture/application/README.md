# Scripture chapter application

`ChapterService` owns the retrieval policy and depends only on the module's Domain and Ports.

Retrieval order:

1. Read the chapter from `ChapterStore`.
2. On `domain.ErrChapterNotFound`, request Midvash.
3. If Midvash fails validation or transport, request GetBible.
4. If both remote sources fail, try the optional embedded offline source.
5. Return `ErrChapterUnavailable` when no source can provide a valid chapter.

Remote sources are sequential by design. Their editions are not treated as interchangeable, so the primary result is used whenever it validates. The service persists only remote chapters with the expected provider and version metadata. Offline content is returned without persistence because it has no verified external source metadata.

Concurrent requests for the same `ChapterReference` share one in-flight retrieval. Stored and fetched chapters are validated before they are returned. The chapter checksum preserves the existing contract: NFC-normalized verse text, collapsed whitespace within each verse, a single space between verses, and SHA-256 over the resulting UTF-8 bytes.

The PostgreSQL adapter uses the existing `bible_chapters` table and does not require a schema migration.
