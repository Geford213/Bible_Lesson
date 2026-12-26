# Transaction Runner and persistence boundaries

The Architecture Checker runs from `backend` as part of the existing CI quality job:

```sh
go run ./tools/architecturecheck
```

## Transaction ownership

- Platform `TransactionRunner.Within` owns `Begin`, `Commit` and `Rollback` for cross-module business operations.
- A repository that participates in an ambient transaction must obtain the restricted `Executor` from `ExecutorFromContext`. It must not open another transaction.
- The checker rejects direct `Begin`/`BeginTx` and manual `Commit`/`Rollback` calls in production code unless the exact file and function are listed in `architecture/transaction_exceptions.json`.
- It reports a possible nested path when a function both opens a transaction and accesses an ambient Platform transaction. For module adapters that call `TransactionRunner.Within` directly, it also requires the callback to retrieve `ExecutorFromContext` (or use an audited transaction wrapper). Rate-limiter reservation methods named `Begin` are not database transactions and are excluded by receiver classification.
- Exception entries require a non-empty reason, exact function names (no wildcards), and become errors when the transaction calls disappear. This prevents a legacy exception from silently becoming permanent.
- Test files and Platform PostgreSQL implementation files are excluded from the direct-call rule: tests may construct isolated transactions, while Platform is the sole infrastructure owner.

## Reviewed standalone transactions

The exception file intentionally retains module-local operations that have a concrete atomicity or isolation requirement:

- Legacy student and staff commands still being migrated: student registration, personal-data deletion, answer submission, question navigation, curator authorization/label changes, Telegram binding, referral-code maintenance, notification preferences and restoration.
- Dashboard aggregation uses a read-only `RepeatableRead` snapshot so all cards and charts represent the same database view.
- Content Catalog authoring/publication methods keep changes to a course, lesson version, question and related materials atomic within the owning module.
- Identity Access staff account, credential, session, MFA, role and audit operations preserve their own security invariants within Identity.
- Analytics outbox batches and Scripture/Telegraph lease claims are worker lifecycle transactions. They lock/claim a bounded batch, commit before external processing, and do not wrap an external API call.
- The legacy `scoped_pool` facade remains the explicit compatibility boundary for runtime-by-default selection, guarded system access and transaction-local Student RLS. Its `Query` path keeps a short transaction open only for the lifetime of the returned rows; it is not a model for new repositories.
- `bootstrapadmin.EnsureInitialAdministrator` retains one startup-lifecycle transaction: a transaction-scoped advisory lock serializes first-admin creation, and the staff account, administrator assignment and audit event must commit together. It runs before the business module graph is available and is not a business-repository transaction.

These are not blanket directory-level allowances. Each exception names the exact method and rationale. When the operation is migrated to Platform Runner or removed, the unused exception fails the checker and must be deleted.

## Runtime and system pools

- Student-facing Learning and Identity persistence receives the runtime pool and applies Student RLS using transaction-local `app.rls_student_id` (and `app.rls_telegram_id` where Telegram identity is the scope).
- The Student Identity repository accepts only the runtime pool. It no longer accepts an unused system-pool argument.
- Business-module PostgreSQL adapters may not reference system/BYPASSRLS pool identifiers or connect to the `bible_system` role directly, except for the exact trusted-worker boundary described below.
- `learning/adapters/postgres/answer_attempt_processing_store.go` is the only module-adapter exception: the trusted grading worker updates answer-attempt processing state across students using the privileged pool. Its constructor and four processing methods are explicitly checked as an exact allowlist; new system-pool consumers in that file or another adapter fail closed.
- Any System pool use in the Composition Root must be listed by exact function in `architecture/system_pool_exceptions.json` with its purpose. The current allowlist covers audited staff-only repositories, the legacy compatibility graph, cross-student worker queues/outbox processing and the staff audit compatibility adapter. New System wiring fails closed by default.
- In the legacy repository compatibility pool, an unmarked call remains on Runtime. Only explicitly trusted system context selects System, and Student and System markers cannot be combined.

## Module boundaries and Public APIs

- Cross-module dependencies target the other module's `api` package; importing a foreign persistence adapter is forbidden.
- A public Module API cannot import pgx, `database/sql`, or its own persistence adapter package.
- Existing Domain leakage checks remain active: exported API declarations cannot expose Domain types through public signatures, aliases or private interfaces.
- Import-cycle detection and stale dependency-exception detection remain active.

## Student RLS guardrails

The checker guards the critical Student transaction propagation seams:
- Learning resolves the ambient Platform Executor, verifies/reuses the matching Student transaction and marks the scoped Executor.
- Identity Student access reuses a matching ambient Student transaction, or opens a short Runtime transaction with transaction-local Student RLS for its standalone advisory read.
- Identity Student identity queries set Student and Telegram RLS context before querying the Student table.
- The legacy scoped-pool boundary retains runtime-by-default selection and transaction-local Student/Telegram RLS setup.

These checks are static architecture guards, not a substitute for PostgreSQL integration tests that prove grants and RLS policies at runtime.
