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

## Telegraph publication and preparation

`ChapterPublisher` publishes only chapters that already exist in `ChapterStore` and
have external source metadata. It builds one plain-text paragraph per verse, hashes
the exact serialized Telegraph nodes with `TelegraphContentChecksum`, checks the
persistent link store, and creates a page only when the matching link is absent.
The Telegraph page checksum is separate from the normalized chapter-text checksum
stored on the chapter.

The Telegraph HTTP client owns the access token and never exposes it through errors.
It bounds request duration, request content size, and response size, and accepts only
HTTPS URLs on `telegra.ph` or `graph.org`.

`TelegraphWorker` claims durable jobs through `TelegraphQueue`, publishes outside
database transactions, then completes or reschedules the job using the lease token.
The PostgreSQL adapter enforces a global limit of two active leases with a short
advisory-locked claim transaction. External HTTP requests happen after that transaction
has committed. Shutdown leaves an in-flight lease to expire rather than retrying work
whose request context was canceled.

The worker backfills references from published and archived lesson versions through
a read-only `PublishedChapterReader`. Backfill uses `EnqueueIfMissing`, which never
reopens completed jobs; explicit `Enqueue` reopens a completed row for a newly
published reference. The reader does not mutate Content & Catalog tables.
