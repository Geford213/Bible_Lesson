# Platform Eventing

## Purpose and guarantees

`eventing` is the business-agnostic integration-event contract for the modular monolith. It is an in-process publication/dispatch API backed by PostgreSQL durability; it is not a message broker.

The design provides **transactional outbox persistence** and **at-least-once delivery attempts** to each snapshotted consumer. It does not provide exactly-once execution for arbitrary side effects. A consumer handler must make its database work idempotent and must not perform non-transactional external I/O.

The legacy Analytics outbox and existing Conversations/Notifications queues remain independent. This package does not automatically bridge or migrate those queues.

## Components and responsibility boundaries

| Component | Responsibility |
|---|---|
| `Envelope` / `NewEnvelope` | Versioned, JSON-serializable integration DTO; validates identifiers, timestamps, aggregate identity and payload size. |
| `Registry` | Declares consumer subscriptions and supported event-version ranges; resolves a compatible handler. |
| `Producer` | Matches an envelope against the registry and snapshots the matching consumer names at publish time. |
| PostgreSQL `Store.Append` | Allocates the aggregate sequence and inserts the Outbox row plus immutable target snapshot using the caller's active transaction executor. |
| `Dispatcher` | Materializes missing per-consumer Delivery rows from Outbox targets. Safe for multiple dispatcher instances. |
| `Worker` | Runs one consumer identity; claims deliveries, renews leases, invokes handlers and records failures. |
| PostgreSQL adapter | Implements durable Outbox, Inbox, Delivery, lease, retry and replay state with parameterized SQL. |
| `TransactionRunner` | Owns transaction begin/commit/rollback and retry of retryable PostgreSQL transaction failures. The adapter does not duplicate transaction ownership. |

Do not publish module Domain entities. Publish stable integration DTOs. Incompatible payload changes require a new `EventVersion`; subscriptions declare inclusive supported version ranges.

## Envelope and publishing

An `Envelope` contains:

- `event_id`: immutable UUID;
- `event_type`: dotted lowercase identifier (for example `learning.lesson_completed`);
- `event_version`: positive payload schema version;
- `producer`, `aggregate_type`, `aggregate_id`;
- `occurred_at`: occurrence timestamp;
- `sequence_number`: zero before persistence; allocated by PostgreSQL during append;
- `payload`: JSON object, maximum 1 MiB;
- optional metadata (maximum 32 entries), correlation ID and causation ID.

Publish inside the same `TransactionRunner.Within` callback as the source business write:

```go
err := txRunner.Within(ctx, func(txCtx context.Context) error {
    // Perform business writes with the executor obtained from txCtx.
    _, err := producer.Publish(txCtx, envelope)
    return err
})
```

The PostgreSQL appender uses `postgres.ExecutorFromContext` and rejects calls without an active transaction. It does not begin, commit, or expose a `pgx.Tx`. The aggregate sequence increment, Outbox insert, target snapshot and source write therefore commit or roll back together. A rolled-back append does not consume an aggregate sequence number.

## Durable lifecycle and state model

### Outbox and targets

Outbox rows are append-only through the application adapter. The event and its target-consumer snapshot are written atomically. The target snapshot is fixed at publication time: adding a subscription later does not retroactively target old events.

Outbox has no application-level delivered status. Per-consumer progress belongs to Deliveries. The current migration does not install an automatic retention, archival or purge job; rows and target snapshots remain until an explicitly designed maintenance process removes them.

### Deliveries

Each `(event_id, consumer_name)` has one Delivery row:

```text
pending --claim--> leased --success--> delivered
                         |--retryable failure--> retry --claim--> leased
                         |--permanent failure / attempts exhausted--> dead_letter
                         |--lease expires below limit--> leased (new token)
```

The initial attempt count is zero. Claim increments it and issues a fresh UUID lease token. Delivery state is independent for each consumer. `delivered` is terminal unless an explicit operator replay resets a dead-lettered delivery; replay does not reset already-delivered deliveries.

### Inbox

Inbox is unique on `(consumer_name, event_id)`. During processing, the adapter creates or reopens a non-processed Inbox record as `processing`, invokes the handler, marks it `processed`, and acknowledges the Delivery in the same database transaction.

If handler work or acknowledgement fails before commit, the transaction rolls back, including the handler's database writes and Inbox transition. The worker records failure separately through `Fail`. If a commit succeeded but the caller lost the acknowledgement, a subsequent attempt sees the processed Inbox row and does not repeat the handler's database effect; it only completes the idempotent delivery acknowledgement when the lease still permits it.

Inbox deduplication is scoped to the consumer. It does not deduplicate external HTTP, Telegram, email or other effects.

## Retry policy

The default `RetryPolicy` is finite:

- maximum attempts: 8;
- initial delay: 1 second;
- maximum delay: 5 minutes;
- deterministic exponential backoff (1s, 2s, 4s, ...), capped at the maximum;
- no random jitter is added by the current policy.

A permanent handler error or reaching the attempt limit moves the Delivery to `dead_letter`. Expired leases at the attempt limit are also moved to dead letter during Claim recovery. Retry scheduling is per consumer. Retryable PostgreSQL connection/shutdown, serialization, deadlock and connection-capacity failures are surfaced as retryable store errors so the long-running worker/dispatcher can continue after the configured poll interval.

The worker and dispatcher stop waiting promptly when their owning context is canceled. Do not treat a retry loop as a substitute for monitoring: surface the optional `OnError` callback and alert on persistent storage failures and growing backlog.

## Lease management and fencing

Claim uses PostgreSQL row locks with `FOR UPDATE SKIP LOCKED`, allowing concurrent workers to claim disjoint rows. A lease records worker identity, random token and expiry. The worker renews the lease periodically (the worker's renewal interval is one third of the configured lease duration).

Process acknowledgement and Fail updates are conditional on event ID, consumer name, worker identity, current lease token, leased status and an unexpired lease. RenewLease also requires the current token. A stale worker whose lease has been reclaimed cannot renew, acknowledge or fail the new owner's lease. The token is the fencing value; worker ID alone is not sufficient.

An expired lease below the attempt limit can be reclaimed after a process restart. The system does not guarantee that a handler which performs external side effects can be stopped at lease expiry; this is why handlers must restrict themselves to database work in the transaction.

## Ordering and concurrency

Ordering is enforced per aggregate and per consumer: a consumer cannot claim a later targeted sequence while an earlier target for that same aggregate and consumer is not delivered, including a target whose Delivery row has not yet been materialized. There is no global ordering across aggregates or consumers.

Dispatcher inserts are conflict-safe. Claims use `SKIP LOCKED`. Inbox uniqueness and the transaction boundary serialize duplicate processing. These mechanisms do not imply exactly-once delivery to external systems.

## Dead-letter and replay

A dead letter retains failure metadata in Inbox and Delivery state. `Store.Replay(ctx, eventID, consumerName)` resets only the selected consumer's dead-letter Delivery to `pending`, clears its lease/error fields, and resets its non-processed Inbox attempt metadata. It does not alter the Outbox event, its target snapshot or another consumer's Delivery. A processed Inbox record cannot be replayed through this method.

Replay is a privileged operational action: call it only through the trusted system-side Store after an operator or authorized application workflow has decided that the underlying failure is corrected. The database role split protects the tables from the runtime login; this adapter method does not itself implement an operator identity, approval workflow or audit trail. Add those controls at the operational/API boundary before exposing replay to staff or end users.

## PostgreSQL roles and permissions

Migration `000048_platform_eventing` creates:

- `platform_event_aggregate_sequences`;
- `platform_event_outbox`;
- `platform_event_outbox_targets`;
- `platform_event_deliveries`;
- `platform_event_inbox`.

It revokes table privileges from `PUBLIC`, `bible_runtime` and `bible_system` before applying narrow grants.

| Surface | `bible_runtime` | `bible_system` |
|---|---|---|
| Aggregate sequence | INSERT; UPDATE of `last_sequence`; SELECT of key/sequence columns only | Inherits runtime grants |
| Outbox | INSERT of event columns only; no SELECT/UPDATE/DELETE | SELECT |
| Outbox targets | INSERT of `event_id, consumer_name`; no SELECT/UPDATE/DELETE | SELECT |
| Deliveries | No direct table access | SELECT, INSERT, UPDATE |
| Inbox | No direct table access | SELECT, INSERT, UPDATE |
| `schema_migrations` | No access | No access |

The system login is a member of `bible_runtime`, not the reverse. It has `BYPASSRLS` for trusted cross-tenant/system work but is not a superuser. The runtime login is not a superuser, has no `BYPASSRLS`, and cannot inherit system privileges. Do not use the system credential in request-serving code.

The adapter's `Store` must be constructed with the trusted `bible_system` pool and a `TransactionRunner` backed by that exact pool. `NewStoreWithRunner` checks pool identity. Append deliberately uses the active caller transaction executor, which must be the runtime business transaction. Composition code must therefore keep the runtime transaction and system worker pool separate.

## SQL and error-data security

All adapter SQL uses fixed statements and bound parameters; values such as event IDs and consumer names are not interpolated into SQL. Event IDs and lease tokens are validated as UUIDs, consumer names and worker IDs are validated, and state-changing lease operations are fenced by the current owner/token/expiry.

The adapter does not log event payloads as part of its normal worker/dispatcher error messages. However, `Fail` stores a truncated (up to 2 KiB) `cause.Error()` string and error type in Inbox/Delivery failure metadata, and the worker may pass storage errors to `OnError` or the default structured logger. Handler authors must not put credentials, tokens, personal data or raw payloads in error strings; use stable, sanitized error messages. Database failure metadata is operational data and needs access control and retention policy.

The system database role is trusted and powerful: it can read the complete Outbox and update delivery/Inbox state. Protect its connection secret, restrict it to worker/administrative processes, and never accept caller-supplied Delivery objects or replay parameters from untrusted clients without an authorization boundary.

## Configuration and running tests

The production composition root supplies separate runtime and system database credentials. Relevant application settings are `DATABASE_USER`, `DATABASE_PASSWORD` and `DATABASE_SYSTEM_PASSWORD`; the system pool must authenticate as `bible_system`. Keep credentials in the deployment secret manager/environment, never in source control or logs.

### Unit and race tests

From the repository root:

```sh
cd backend
go test -p=4 -parallel=4 ./internal/platform/eventing/...
go test -race -p=4 -parallel=4 ./internal/platform/eventing/... ./internal/platform/postgres
```

The PostgreSQL adapter integration test is intentionally not a silent local skip in the required CI job. The mandatory CI job provisions a disposable hardened PostgreSQL instance named `bible_platform_eventing_test`, creates independent `bible_runtime` and `bible_system` login URLs to that same instance, applies migrations through `000048` as `bible_migrator`, and invokes `scripts/ci/run_platform_eventing_integration.sh`.

That script requires all of the following variables and exits non-zero if any are absent: `CI_POSTGRES_IMAGE`, `MIGRATIONS_DATABASE_URL`, `PLATFORM_EVENTING_RUNTIME_TEST_DATABASE_URL`, `PLATFORM_EVENTING_SYSTEM_TEST_DATABASE_URL`, and `PLATFORM_EVENTING_INTEGRATION_REQUIRED=1`. It verifies the migration ledger is clean at version 48, checks the exact database/user identity and same PostgreSQL server for both connections, verifies the role attributes and privileges, then runs:

```sh
cd backend
go test -race -p=4 -parallel=4 -count=1 -run '^TestPostgresEventingIntegration$' -v ./internal/platform/eventing/adapters/postgres
```

The integration test uses real PostgreSQL and separate runtime/system pools. It covers transactional append/rollback, permissions, per-consumer delivery, Inbox deduplication, retry/dead-letter/replay, lease expiry and fencing, concurrent claims and processing, process restart, PostgreSQL backend disconnect, recovery, and cancellation behavior. CI also runs migration apply/privilege/rollback/re-apply checks through `scripts/ci/check_platform_eventing_migration.sh`.

The resilience scenarios are part of the PostgreSQL integration test and Eventing worker/dispatcher unit tests; there is no separate standalone resilience binary or production-database test mode. Never point these tests at production. Use a disposable database with the same role separation as CI.

## Operational limitations

- No automatic Outbox/Inbox/Delivery retention, archival or purge job is included.
- No built-in metrics endpoint, backlog alerting, dead-letter dashboard, replay approval workflow or replay audit trail is provided by this package.
- Backoff is deterministic and has no jitter.
- A handler that performs external I/O can outlive a lease or repeat an external effect; external work needs a separate durable outbox and idempotency strategy.
- Eventing is PostgreSQL-backed and shares its availability and capacity limits; it is not a substitute for a dedicated broker when cross-service streaming, independent scaling or broker-level retention is required.
