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


## Runtime integration and compatibility

The live `cmd/api/workers.go` Composition Root constructs the Scripture module
from the Midvash, GetBible, optional embedded-offline, PostgreSQL and Telegraph
adapters. It supplies the module's ChapterService, ChapterPublisher and optional
TelegraphWorker to the public `api` facade. The Telegram bot consumes that facade
through the compatibility bridges in `internal/telegrambot/scripture_compat.go`.

When `TELEGRAPH_ACCESS_TOKEN` is absent, chapter retrieval and database-only
cached-link reads remain available; the publication worker is not started. When
the token is configured, the durable PostgreSQL worker starts with a global
two-job lease limit. Both source adapters are initialized without network access;
remote HTTP calls occur only when an uncached chapter is requested.

Content & Catalog still inserts Telegraph preparation jobs inside the same
transaction that publishes a lesson version, using the existing
`repository/lesson_publication.go` SQL seam. The new Scripture queue claims those
same rows. The transaction-bound helper was intentionally not moved into
Scripture because it belongs to Content & Catalog's publication transaction.
The periodic backfill is a read-only Scripture adapter over published lesson
versions and does not replace that transactional enqueue.

The old `service.BibleChapterService`, `repository.BibleChapterRepository` and
legacy Telegram Telegraph publisher/worker implementations remain available as
deprecated compatibility code for old callers and their existing tests, but are
no longer constructed by the live Composition Root. No schema migration was added.

The offline source adapter is implemented, but the bundled chapters directory
currently contains only its README and no chapter data files. Therefore the
offline fallback is not populated in this repository yet; remote-source failure
will still result in `ErrChapterUnavailable` until data is supplied.
