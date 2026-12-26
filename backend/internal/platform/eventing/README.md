# Platform Eventing

`eventing` is the business-agnostic Integration Event contract for the modular monolith.
It is an in-process publication API backed by PostgreSQL durability, not a broker.

## Envelope contract

`Envelope` is JSON serializable and contains:

| Field | Type | Requirement |
|---|---|---|
| `event_id` | UUID string | Required, immutable, globally unique |
| `event_type` | Dotted lowercase identifier | Required, e.g. `learning.lesson_completed` |
| `event_version` | Positive integer | Required; version of the payload schema |
| `producer` | Lowercase identifier | Required |
| `aggregate_type` | String, 1..128 bytes | Required |
| `aggregate_id` | String, 1..256 bytes | Required |
| `occurred_at` | RFC3339/JSON timestamp | Required |
| `sequence_number` | Non-negative integer | Zero before append; assigned by PostgreSQL on append |
| `payload` | JSON object | Required, maximum 1 MiB |
| `metadata` | String map | Optional, at most 32 entries |
| `correlation_id` / `causation_id` | String / UUID | Optional |

`NewEnvelope` creates a UUID and UTC occurrence time and serializes a JSON-safe
integration DTO. Do not pass module Domain entities. Incompatible payload changes
require a new `EventVersion`; consumers declare inclusive supported ranges
through `Subscription`.

## Transactional publishing

Register consumers in `Registry`, build a `Producer` with the PostgreSQL appender,
then call `Producer.Publish` from a `TransactionRunner.Within` callback:

```go
err := txRunner.Within(ctx, func(txCtx context.Context) error {
    // Perform business writes with the executor obtained from txCtx.
    // The event and consumer target snapshot join that same transaction.
    _, err := producer.Publish(txCtx, envelope)
    return err
})
```

The PostgreSQL appender uses only `postgres.ExecutorFromContext`. It rejects calls
without an active transaction. It never begins, commits, or exposes a `pgx.Tx`.
A rollback removes both the source write and the outbox event.

## Dispatch and consumer execution

`Dispatcher` materializes one delivery row per snapshotted consumer.
Each `Worker` processes exactly one consumer name. Delivery state, retry count,
lease token, and acknowledgement are independent per consumer.

Handlers receive a transaction context. Keep them to database work only.
Do not perform Telegram, HTTP, email, or other external side effects in the
handler. Such work needs its own durable outbox and a separate delivery process.

The PostgreSQL adapter uses row locks with `FOR UPDATE SKIP LOCKED`, lease-token
fencing, and bounded lease renewal. An expired lease can be reclaimed after
process restart. Failures use finite exponential backoff; permanent failures
and exhausted attempts become dead letters. `Store.Replay` resets only the
selected consumer's dead-letter delivery.

Ordering is per aggregate and per consumer. A consumer cannot claim a later
sequence while an earlier targeted delivery for that aggregate is not
acknowledged. No global ordering is promised.

## Compatibility and adoption

The legacy Analytics outbox and existing Conversations/Notifications queues
remain independent. Eventing does not read or publish legacy business events
automatically. Modules should migrate deliberately to avoid duplicate side effects.


## Runtime recovery

Long-running dispatchers and consumer workers retry transient PostgreSQL
connection/shutdown, serialization, deadlock, and connection-capacity errors.
Retries use the configured poll interval, stop promptly on context cancellation,
and are reported through the optional `OnError` callback (or the default
structured logger). Configuration and validation errors are returned instead
of being retried forever.

A handler's database writes, Inbox processed marker, and delivery acknowledgement
remain one transaction. If the connection is lost before commit, PostgreSQL
rolls that transaction back and the lease can be reclaimed after expiration;
if commit reached PostgreSQL but its acknowledgement was lost, Inbox
deduplication prevents the handler's database effect from being applied twice.
