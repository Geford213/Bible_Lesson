# Scripture public API

The `api` package is the only supported package surface for other modules and
inbound adapters that need Scripture functionality. It exposes transport-neutral
chapter DTOs and capability interfaces; it does not expose the module's Domain,
Ports, PostgreSQL models, source clients, or Telegraph HTTP client.

Use `api.NewScripture` in the Composition Root with the module's application
chapter service, Telegraph publisher, and worker. The returned facade provides:

- `ReadChapter` for validated chapter retrieval;
- `PublishChapterPage` for durable Telegraph publication;
- `ReadCachedChapterURL` for database-only URL lookup;
- `RunTelegraphWorker` for worker lifecycle management.

The public chapter reference uses the canonical 1–66 book ID and a positive
chapter number. An omitted translation is normalized to the Synodal translation.
Returned chapter and verse values are copied into public DTOs so callers do not
share mutable slices with the Application layer.

During the transition, the Telegram adapter also provides
`NewScriptureChapterPublisher` and `NewScriptureTelegraphWorker` bridges. They
allow the existing Telegram Bot API contracts to consume the new facade without
changing the current Composition Root in the same migration step.
