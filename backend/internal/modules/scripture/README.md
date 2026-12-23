# Scripture module

Scripture is the first capability moved into the modular backend structure.

- `domain` owns the chapter, verse, book, translation, checksum and Telegraph job model.
- `ports` defines the Application-facing persistence, source, publisher, queue and reader contracts.
- `application` owns retrieval, publication and worker use cases.
- `adapters` implements source HTTP clients, PostgreSQL persistence, Telegraph HTTP and published-content reads.
- `api` exposes the only supported integration surface for other modules and inbound adapters.

The public API returns stable DTOs and lifecycle interfaces. It does not expose
internal Domain values, Ports, PostgreSQL models or adapter types. Construct it in
the Composition Root with the module's application services:

```go
scripture := scriptureapi.NewScripture(chapterService, chapterPublisher, telegraphWorker)
```

The `telegrambot` package provides bridges from this API to its existing publisher
and worker contracts. The current Composition Root has not yet been switched to
the new dependency graph; see `application/README.md` for the precise transition
boundary and known offline-data limitation.
