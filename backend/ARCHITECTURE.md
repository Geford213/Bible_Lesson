# Go backend architecture guardrails

## Status and scope

This document establishes dependency rules for the backend's move toward a Modular Monolith, DDD-lite and Hexagonal Architecture. The system combines explicit business modules with transitional legacy adapters; module boundaries are enforced by the architecture checker and Composition Root. This document distinguishes completed module integrations from compatibility paths that remain to be removed.

The Go module is github.com/Quantum103/Telegramm-Bot/backend and targets Go 1.27. The module inventory below describes the current source layout and must be kept in sync with the Composition Root and Architecture Checker.

## Current backend shape

The backend combines legacy layered packages with bounded business modules. Legacy capabilities still use the shared service/repository layout; migrated capabilities live under internal/modules/<module-name>. The Composition Root assembles both styles during the transition:

- cmd/api contains the process entry point and the application wiring. The Composition Root is currently spread across files such as application.go, application_services.go, infrastructure.go, server.go, telegram.go and workers.go.
- internal/domain contains shared business entities, value-like structures and domain errors. It is not yet split into business bounded contexts.
- internal/service contains application/business services and store interfaces. For example, LearningService receives store interfaces rather than constructing PostgreSQL repositories itself.
- internal/repository contains PostgreSQL persistence implementations and query logic.
- internal/httpserver and internal/telegrambot are inbound adapters for HTTP/Mini App and Telegram updates, respectively.
- internal/platform/postgres and internal/platform/redis provide low-level PostgreSQL pool and Redis client capabilities without business policies.
- internal/database currently acts as a compatibility facade over internal/platform/postgres so existing constructors and Composition Root code retain their current API.
- internal/config is a compatibility facade over internal/platform/config so existing packages can keep importing the legacy configuration API.
- internal/auth, internal/bootstrapadmin and internal/docximport provide supporting infrastructure or capabilities.

Business capabilities use the standard module layers under internal/modules: scripture, identityaccess, contentcatalog, learning, mentorship, conversations, notifications and analytics. They are in-process modules, not independently deployed services. Some inbound and data-migration compatibility paths still wrap legacy packages and are scheduled for removal only after consumer cutover and functional-equivalence checks. The Platform layer lives under internal/platform/postgres, internal/platform/redis and internal/platform/sourcehttp; internal/database/postgres.go remains a compatibility facade over the PostgreSQL Platform adapter. Do not move or rename unrelated packages as part of a capability migration.

## Target module layout

New business capabilities should be introduced under internal/modules/<module-name>, using only these package layers:

- domain: entities, value objects, invariants, domain services and domain errors.
- application: use cases, orchestration, transaction boundaries and application-level policies.
- ports: interfaces required by the application or domain, including repository, clock, messaging and external-service contracts.
- adapters: implementations of ports and inbound delivery mechanisms, such as PostgreSQL, Redis, HTTP, Telegram and external API clients.
- api: the module's intentionally public integration surface for other modules and inbound adapters.

A module may contain subpackages under each layer (for example, adapters/postgres or application/commands). A package directly at the module root or under an unknown layer is not part of the convention and is rejected by the checker.

## Layer responsibilities

### Domain

Domain is the core business model of one module. It owns business language, invariants and decisions that remain true regardless of HTTP, Telegram, PostgreSQL, Redis or deployment.

Domain must not depend on Application, Ports, Adapters, Platform or another module. Within a module, Domain packages may depend only on other Domain packages from that same module. Keep I/O, framework types, database models and transport DTOs out of Domain.

### Application

Application implements use cases. It coordinates domain objects, validates the application workflow, invokes ports and controls transaction boundaries. It should remain independent of delivery frameworks and infrastructure implementations.

Application may depend on its own module's Domain and Ports. It may call another module only through that module's public api package. It must not import Adapters, Platform or legacy concrete infrastructure packages.

### Ports

Ports are interfaces at the boundary of the business capability. Define an interface in the module that needs the capability; do not make Application depend on a concrete repository or client. Outbound ports describe what the use case needs. Inbound ports can describe the module's use-case entry points.

A module's Ports may depend on its own Domain, but must not depend on Adapters, Platform or another module. Ports are not a shared cross-module integration API.

### Adapters

Adapters translate external protocols and infrastructure into module ports. Examples include PostgreSQL repository implementations, Redis-backed implementations, Telegram handlers, HTTP handlers, external API clients and event-delivery adapters.

Adapters may depend on their own module's Domain, Application and Ports, and may use shared Platform components. They implement the interfaces defined inward. An adapter must not import another module's internal packages; cross-module collaboration goes through the other module's public api.

### Public module API

The api package is the only package surface other modules may import. Keep it small and intentional: use-case facades, stable commands/queries, result DTOs and integration-event contracts. Do not expose repository implementations, persistence models, internal domain aggregates or adapter types.

A module's api may depend on its own Domain and Application. It must not expose Ports or Adapters and must not orchestrate another module. Do not share one module's Domain types directly with another module; translate at the integration boundary.

## Dependency rules

Dependencies point inward:

1. Domain depends only on Domain in the same module and the Go standard library.
2. Ports depend only on Domain in the same module and neutral data types.
3. Application depends on its own Domain and Ports; peer modules are accessed only through their public api.
4. Adapters depend inward on their own Domain, Application and Ports, plus shared Platform capabilities.
5. Platform does not depend on business modules or business policies.
6. cmd packages are Composition Roots and may assemble modules, Platform components and delivery adapters.
7. No package outside cmd may import a cmd package.

Go package import cycles are forbidden everywhere, including tests. The architecture checker reports the source file, line and cycle path.

## Interaction between business modules

Modules collaborate through an explicit public api or a deliberately designed integration event. One module must not reach into another module's domain, application, ports, adapters or repository packages. Do not create shared database repositories that let one module write another module's tables or bypass its use cases.

Prefer an application-level call through the other module's api for synchronous work. Use integration events for asynchronous reactions and eventual consistency. Keep event payloads stable and independent from internal aggregate representations. Avoid circular module dependencies; when two capabilities need each other, extract a neutral contract or redesign ownership rather than adding reciprocal imports.

## Current module ownership and integration paths

### Identity & Access

The identityaccess module owns identity and access capabilities that are shared by the HTTP and Mini App delivery layers:

- Staff authentication, password changes, MFA enrollment and verification, trusted-device sessions, staff sessions, account administration, roles and staff audit contracts.
- Student identity/profile operations and Telegram Mini App session creation, validation and revocation.

The public integration surface is internal/modules/identityaccess/api. Production student registration/profile reads and writes are routed through this API from the Composition Root; the legacy StudentService is only a DTO compatibility adapter. Identity & Access is not responsible for learning progress, labels, curator assignment or course enrollment. Mini App automatic curator assignment goes through Mentorship's public API. The privacy export/erasure aggregator remains a temporary cross-module adapter and must not be folded back into Identity; it is a remaining legacy-cleanup item. HTTP handlers use the module API for identity operations instead of importing its Domain, Ports or Adapters.

### Content Catalog

The contentcatalog module owns course and lesson catalog data, authoring, draft revisions, publication, lesson versions, question content and the associated trusted grading material.

Its public API has three distinct capabilities:

- Catalog: learner-safe course, lesson and question projections.
- Authoring: authenticated staff-facing commands and DTOs for editing and publication.
- LearningContent: a trusted in-process contract used by Learning to resolve exact published lesson versions and their grading material.

Learner-facing DTOs intentionally omit expected answers, correctness flags, grading criteria and staff notes. The trusted LearningContent contract is not a learner response contract and must not be copied into HTTP/Mini App learner responses. Cross-module code must import contentcatalog/api only.

The production Composition Root constructs the Content Catalog PostgreSQL and document adapters, creates its Application services, and publishes the Catalog, Authoring and LearningContent facades. The former production CatalogRepository and ContentRepository implementations were removed from internal/repository; test-only compatibility adapters remain in _test.go files to preserve repository integration coverage. Do not reintroduce production callers that reach into Content Catalog Domain, Ports or Adapters.

### Scripture

The scripture module owns chapter references, validation rules, source fallback, persisted chapter read models, Telegraph link publication and its background worker. Its public API provides stable chapter and verse DTOs.

The public constructor accepts API-owned provider interfaces. The Composition Root adapts the Scripture Application services to those interfaces; the translation between API DTOs and Scripture Domain types stays in the Composition Root adapter. A caller of scripture/api must not need to implement a method whose signature contains scripture/domain types.

### Learning and immutable course-run snapshots

Learning remains in the legacy application and persistence packages. It owns course enrollment, run state, student progress, submitted answers and curator review workflows. The Content Catalog module owns the source course/lesson content and its version lifecycle; Learning does not write Content Catalog's tables through a shared repository.

The Composition Root bridge in cmd/api/learning_content_adapter.go consumes contentcatalog/api and translates its DTOs into the legacy Learning contracts. This is a compatibility boundary, not permission for internal/service or internal/repository to import Content Catalog internals.

When a new course run is created, Learning snapshots the selected lesson IDs, lesson version IDs and positions into course_enrollment_lessons. Resuming an existing active, paused or superseded run reads those stored snapshot rows; it does not resolve the course's latest published versions again. Publishing a later revision or extending a course therefore affects new runs without silently rewriting the content selected by an existing run. Content Catalog keeps archived lesson versions available so Learning can continue reading the exact version stored in the run snapshot.

### Public API boundary

The api package is the only cross-module integration surface. Public contracts should use module-owned commands, DTOs and stable errors; they must not expose Domain aggregates or Domain value objects, even indirectly through an unexported package-local interface or type alias used in an exported declaration. Domain-to-API mapping belongs inside the module or its explicit adapter boundary. Identity & Access may re-export stable error sentinel variables as `error` values so inbound adapters can use `errors.Is` without importing Domain; those values do not expose Domain types in DTOs or method signatures.

The Architecture Checker verifies this exported surface in addition to import layering, forbidden legacy dependencies, stale exceptions and Go package cycles. It resolves local API type aliases and private interface references across files, so hiding a Domain type behind an unexported name does not make it an acceptable public contract.

## Platform boundary

internal/platform is for reusable technical capabilities that have no business ownership: database and Redis connection management, transaction runner primitives, clocks, IDs, logging, metrics, tracing, configuration decoding, HTTP client defaults, message broker clients and common security primitives.

Platform must not contain course, lesson, student, curator, referral or staff business policies. It must not import module packages or legacy business packages. Modules use Platform only from Adapters; Domain, Application and Ports do not depend on Platform. If a capability has business meaning or a business-specific interface, it belongs to its module rather than Platform.

Shared infrastructure should be exposed through small interfaces owned by the consuming module. Adapters receive concrete pools/clients from the Composition Root and implement the ports. Do not pass pgxpool.Pool, redis.Client, HTTP framework contexts or Telegram SDK objects into Domain or Application. Do not let one module reuse another module's repository. Cross-cutting transaction/outbox facilities may be implemented in Platform, but transaction decisions and business event semantics remain in Application/Domain.

## Composition Root

cmd/api is the current Composition Root. It is responsible for reading configuration, creating shared infrastructure, constructing repositories and adapter implementations, injecting them into application services, registering HTTP/Telegram delivery adapters, starting workers and controlling lifecycle/shutdown.

The Composition Root is the only place where concrete implementations are selected and object graphs are assembled. It may know about all modules and adapters. Business rules, validation workflows and query logic do not belong there. Keep the existing wiring files as-is unless a later migration task explicitly changes them.

## Transitional rules enforced against the current packages

The current structure is not forcibly migrated. The checker nevertheless prevents new dependencies that would make the target architecture harder to reach:

- internal/domain cannot import another local backend package.
- internal/service cannot import internal/repository, internal/httpserver or internal/telegrambot.
- internal/repository cannot import internal/service, internal/httpserver or internal/telegrambot.
- internal/httpserver and internal/telegrambot cannot import one another.
- internal/database is an explicit compatibility facade and may use internal/platform for technical PostgreSQL pool plumbing; this bridge does not permit Domain or Application packages to depend on Platform.
- internal/config is an explicit compatibility facade and may use internal/platform/config; new packages should import Platform Config directly rather than adding new dependencies on the facade.
- only cmd packages may import packages under cmd.

HTTP and Telegram adapters may continue using the existing application and persistence packages while they remain in the legacy layout. These are transitional boundaries, not a reason to add new business logic to the adapters.

## Gradual migration approach

Do not move all packages in one operation. For each future slice:

1. Identify one business capability and its ownership.
2. Define its Domain model and invariants.
3. Define Application use cases and the Ports they need.
4. Add Adapters for existing persistence and delivery mechanisms.
5. Publish only the required api contracts.
6. Wire the module in cmd/api.
7. Move callers incrementally and remove legacy dependencies when no longer needed.

The architecture checker starts enforcing the module rules as soon as internal/modules packages appear. No temporary module-wide wildcard exception is available. Legacy exceptions are exact importer/import pairs with a required explanation; obsolete exceptions fail the check and must be removed.

## Validation

Run from the backend directory:

- go test ./tools/architecturecheck
- go run ./tools/architecturecheck
- gofmt -l ./cmd ./internal ./tools
- go vet ./...
- go test ./...

The existing CI backend-quality job runs the architecture checker in addition to its existing formatting and static-analysis steps. The existing Go test job remains the only full backend test run; no separate E2E or performance pipeline is added.


## Scripture module integration

`internal/modules/scripture/api` is the only supported entry point for other
modules and inbound adapters that need chapter retrieval or Telegraph publication.
It exposes stable chapter DTOs and API-owned provider interfaces while keeping
Domain, Ports, PostgreSQL adapters and external API clients private to the module.

The Composition Root in `cmd/api/workers.go` constructs the Scripture Application
and PostgreSQL/HTTP adapters. `cmd/api/scripture_adapters.go` translates between
the public Scripture DTOs and the Application's Domain-based ports before passing
the public facade to Telegram. Do not add direct imports of Scripture Domain,
Application, Ports or Adapters to legacy feature packages. Use the public API at
integration boundaries, and keep persistence and transaction ownership inside
the appropriate module boundary.

Content & Catalog continues to enqueue preparation jobs inside its lesson publication
transaction. Scripture's queue consumes the same durable job table, and the periodic
backfill uses a read-only adapter. This preserves the Content & Catalog transaction
boundary without making Scripture write Content & Catalog data.


### Analytics and integration events

Analytics owns the asynchronous integration-event inbox and its event-processing use case. Source tables append privacy-minimized records to `integration_events_outbox` through migration-owned SECURITY DEFINER triggers in the same PostgreSQL transaction as the source change. No business Application service synchronously calls Analytics, and no external API is invoked by the worker.

The Analytics PostgreSQL adapter leases events with `FOR UPDATE SKIP LOCKED`, persists each source event into `analytics_events` under a unique `source_event_id`, and acknowledges the outbox row in the same transaction. Concurrent workers cannot lease the same pending row; a retry after a transient failure leaves the source event pending, while a previously ingested source ID is deduplicated.

Event payloads contain identifiers and state attributes only. They never contain student answers, message bodies, Telegram identifiers, profile names or credentials. The outbox and inbox are not accessible to `bible_runtime`; the worker uses narrowly scoped `bible_system` SELECT/UPDATE and INSERT grants. These grants do not alter RLS or the data privileges of existing business modules.

The dashboard remains backed by its current live, authorization-scoped read queries. The new event stream is an integration foundation, not a claim that the dashboard projection has been migrated. Replacing those queries requires a separate projection design and explicit parity checks for existing filtering, access scope and aggregate semantics.


## Final legacy-path audit

The final audit is deliberately ownership- and consumer-based: a legacy file is removed only when every production consumer has moved to a module Public API and the replacement has behavioral, authorization, RLS and transaction-parity coverage. A compatibility adapter is not treated as a completed migration merely because it delegates to a module facade.

### Cut over in this stage

- Student registration/profile persistence is owned by Identity & Access. The production Telegram registrar and Mini App registrar both call Identity & Access; the legacy StudentService remains only as a temporary dependency of the unfinished Learning compatibility workflow, not as the Telegram registration entry point.
- Telegram automatic curator assignment is provisioned explicitly by Mentorship. Identity registration no longer uses a type assertion on its registrar to discover and invoke assignment behavior.
- Content Catalog's production repository paths have already been removed. The remaining Content Catalog compatibility aliases are test-only adapters in `_test.go` files.
- Analytics event ingestion is owned by the Analytics module and uses the transactional outbox. The legacy dashboard queries remain in place until the event-backed projection has parity coverage.

### Legacy paths intentionally retained

| Capability | Remaining production compatibility path | Why deletion is not safe yet | Required cutover before removal |
| --- | --- | --- | --- |
| Learning | `cmd/api/learning_composition.go`, `cmd/api/learning_student_adapter.go`, `internal/service/learning*.go`, Learning-owned queries in `internal/repository` | Production still uses legacy fallback for course start/active-course projection, lesson completion and review metadata. The current Learning module APIs cover only the migrated use cases. | Move every learner/curator workflow and processing transition behind Learning/Mentorship APIs; remove fallback branches only after transaction, RLS, idempotency, progress and review parity tests pass. |
| Conversations | `modules/conversations/adapters/legacy` and `cmd/api/module_legacy_adapters.go` backed by `ConversationRepository` | HTTP, Telegram and delivery workers still use legacy transport DTOs, while the module Store delegates persistence to the old repository. | Move SQL and delivery state into Conversations-owned PostgreSQL adapters, switch inbound consumers to API DTOs, and verify ordering, authorization, unread/read state and retry semantics. |
| Mentorship | `modules/mentorship/adapters/legacy` backed by `StaffManagementRepository` and `CuratorLearningRepository`; legacy DTO bridge in `cmd/api/module_legacy_adapters.go` | Assignment and review operations are exposed through a module API, but the persistence implementation and parts of staff management remain legacy-owned. | Move assignment history, referral-derived assignment and curator review persistence into Mentorship adapters; cut over staff and Telegram consumers and preserve assignment locking/audit behavior. |
| Notifications | `modules/notifications/adapters/legacy` backed by `StaffTelegramRepository` and `StaffEventNotificationRepository` | The module API exists, but delivery binding/preferences/history/outbox persistence is still delegated to legacy repositories and worker DTOs. | Move delivery and preference stores to Notifications adapters, switch worker and staff consumers to API contracts, and verify retry/lease/idempotency and Telegram-outside-transaction behavior. |
| Referrals | `service.StaffReferralService` and `legacyStaffReferralStoreAdapter` for staff links, lesson links and attribution | The Referrals module currently exposes the course-mode policy contract; it does not yet own all referral link, attribution and assignment workflows. | Move link issuance, attribution and referral assignment into Referrals Application/API and its own persistence adapter; verify HMAC compatibility and curator-only course policy. |
| Identity privacy | `repository.StudentRepository` through the Mini App personal-data dependency | Export/erasure spans Learning, Conversations, Mentorship and Notifications; routing the full operation through Identity alone would violate ownership and could leave partial deletion. | Introduce explicit module-owned export/erasure contracts and one privacy orchestration boundary with transactional and retry semantics, then remove the legacy aggregator. |
| Analytics dashboard | `repository/dashboard_statistics*.go` and legacy dashboard service | The new outbox is an ingestion stream, not a replacement for currently authorization-scoped live aggregates. | Build event-backed projections and compare every role filter, time window, aggregate and recent-registration result against the existing dashboard before switching reads. |

### Enforced rule for future changes

New module PostgreSQL or other adapters must not import `internal/service` or `internal/repository` directly. Transitional imports are permitted only from an explicitly named `internal/modules/<module>/adapters/legacy` package. This makes the remaining legacy bridges visible and prevents new cross-module persistence dependencies from being introduced while the existing consumers are migrated.

The remaining entries above are known blockers, not approved permanent architecture. The legacy packages may be deleted only when their row no longer has production consumers and the required parity coverage is green.
