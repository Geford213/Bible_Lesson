# Scripture module

Scripture is the first capability moved into the modular backend structure.

- `domain` owns the chapter, verse, book, translation, checksum and Telegraph job model.
- `ports` defines the Application-facing persistence, source, publisher, queue and reader contracts.
- `application` owns retrieval, publication and worker use cases.
- `adapters` implements source HTTP clients, PostgreSQL persistence, Telegraph HTTP and published-content reads.
- `api` exposes the only supported integration surface for other modules and inbound adapters.

The public API returns stable DTOs and capability contracts. It does not expose
internal Domain values, Ports, PostgreSQL models or adapter types to ordinary
callers. Construct it in the Composition Root using the module's application
services, as the live `cmd/api/workers.go` now does:

```go
scripture := scriptureapi.NewScripture(chapterService, chapterPublisher, telegraphWorker)
```

The `telegrambot` package contains narrow bridges from this API to the existing
bot publisher and worker lifecycle interfaces. This preserves current Telegram
bot constructors while keeping the Composition Root on the new Scripture
Application and Adapter graph.

Content & Catalog continues to enqueue Telegraph jobs transactionally with lesson
publication through its existing repository seam. Scripture owns job claiming,
backfill, page creation and link persistence. No schema migration was needed.

The offline source implementation is wired, but `adapters/offline/chapters`
currently contains only its README and no chapter data files. The fallback is
therefore optional infrastructure rather than a populated offline Bible corpus.
