# Go backend architecture guardrails

## Status and scope

This document establishes dependency rules for the gradual move toward a Modular Monolith, DDD-lite and Hexagonal Architecture. It does not claim that the current backend already follows that target architecture. Existing packages remain in place; migration is expected to happen one business capability at a time.

The code baseline used for this document is the main branch at commit f0a15d1f80d01b252805f8fb77f8c0d129f0132a. The Go module is github.com/Quantum103/Telegramm-Bot/backend and targets Go 1.27.

## Current backend shape

The backend is currently a layered monolith with shared technical packages, rather than a set of independently bounded business modules:

- cmd/api contains the process entry point and the application wiring. The Composition Root is currently spread across files such as application.go, application_services.go, infrastructure.go, server.go, telegram.go and workers.go.
- internal/domain contains shared business entities, value-like structures and domain errors. It is not yet split into business bounded contexts.
- internal/service contains application/business services and store interfaces. For example, LearningService receives store interfaces rather than constructing PostgreSQL repositories itself.
- internal/repository contains PostgreSQL persistence implementations and query logic.
- internal/httpserver and internal/telegrambot are inbound adapters for HTTP/Mini App and Telegram updates, respectively.
- internal/platform/postgres and internal/platform/redis provide low-level PostgreSQL pool and Redis client capabilities without business policies.
- internal/database currently acts as a compatibility facade over internal/platform/postgres so existing constructors and Composition Root code retain their current API.
- internal/config is a compatibility facade over internal/platform/config so existing packages can keep importing the legacy configuration API.
- internal/auth, internal/bootstrapadmin and internal/docximport provide supporting infrastructure or capabilities.

The first migrated business capability is internal/modules/scripture. It contains the api, domain, ports, application and adapters layers; other capabilities remain in the legacy packages and are migrated incrementally. The Platform layer has also begun to emerge under internal/platform/postgres, internal/platform/redis and internal/platform/sourcehttp; internal/database/postgres.go remains a compatibility facade over the PostgreSQL Platform adapter. Do not move or rename unrelated packages as part of a capability migration.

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

- go run ./tools/architecturecheck
- gofmt -l ./cmd ./internal ./tools
- go vet ./...
- go test ./...

The existing CI backend-quality job runs the architecture checker in addition to its existing formatting and static-analysis steps. The existing Go test job remains the only full backend test run; no separate E2E or performance pipeline is added.


## Scripture module transition

`internal/modules/scripture/api` is the only supported entry point for other
modules and inbound adapters that need chapter retrieval or Telegraph publication.
It exposes stable chapter DTOs and lifecycle contracts while keeping Domain, Ports,
PostgreSQL adapters and external API clients private to the module.

The Telegram adapter contains bridges from this public API to the existing
`ChapterPagePublisher` and worker `Run` contracts, keeping bot constructors
source-compatible. The live `cmd/api/workers.go` Composition Root now constructs
the new Scripture Application and PostgreSQL/HTTP adapters and passes the public
API to Telegram. Legacy service, repository and Telegram Telegraph implementations
remain deprecated compatibility code and are no longer started by the application.
Do not add direct imports of Scripture Domain, Application, Ports or Adapters to
legacy feature packages. Use the public API from inbound adapters, and keep
persistence and transaction ownership inside the appropriate module boundary.

Content & Catalog continues to enqueue preparation jobs inside its lesson publication
transaction. Scripture's queue consumes the same durable job table, and the periodic
backfill uses a read-only adapter. This preserves the Content & Catalog transaction
boundary without making Scripture write Content & Catalog data.
