# Mentorship, Conversations и Notifications

## Владение данными и бизнес-правилами

- **Mentorship** владеет назначениями куратора, переводами между кураторами, очередью ручной проверки, решениями по попыткам и применением curator/referral assignment.
- **Conversations** владеет диалогами, участниками, сообщениями, режимами чата/урока, unread/read state и Telegram delivery outbox для сообщений/ответов куратора.
- **Notifications** владеет привязкой Telegram сотрудников, их предпочтениями/тихими часами, историей и outbox событийных уведомлений сотрудникам.
- **Learning** остаётся владельцем Course Run, Lesson Enrollment, student answer/progress и AI grading transitions.

## Межмодульные контракты

Входящие HTTP/Telegram адаптеры продолжают получать совместимые transport DTO через Composition Root compatibility adapters. Они не выполняют SQL. module_composition.go создаёт public API трёх новых модулей и связывает их с Composition Root.

Межмодульные вызовы используют public API: Mentorship публикует изменения Conversations, Learning вызывает Mentorship для назначения координатора, а transports вызывают Conversations/Notifications/Mentorship через compatibility adapters.

## Транзакционные границы

- Ручное назначение, завершение назначения, пересинхронизация conversation participants, передача curator-mode Course Run и перенаправление pending delivery остаются одной PostgreSQL-транзакцией в repository adapter; транзакцию вызывает Mentorship Application через свой Store port.
- При запуске curator-mode Course Run Learning владеет Student Unit of Work. mentorshipCourseCoordinatorAdapter вызывает Mentorship public API, который использует platformpostgres.StudentTransactionFromContext и ConversationRepository.EnsureCourseCoordinatorInTransaction. Этот метод принимает ambient pgx transaction, не вызывает Begin, Commit или Rollback, а глобальный подсчёт нагрузки координаторов делает только через bible_system pool.
- Проверка ответа куратора сохраняет attempt review, audit event и feedback message/outbox внутри той же транзакции существующего repository adapter, вызываемого из Mentorship Store.
- Conversations repository operations use Platform TransactionRunner for multi-statement workflows. Standalone calls own their transaction; calls made from a Learning Student Unit of Work or another trusted Platform transaction reuse ExecutorFromContext instead of opening a nested transaction. Student-scoped calls validate or establish the matching transaction-local RLS identity before querying. Message persistence, administrator/curator delivery outbox records and response-wait generations remain one atomic unit.
- Создание student/curator сообщений и их delivery outbox остаётся атомарным в Conversations Store adapter.
- Telegram staff-event delivery queue, claim, retry, cancellation, quiet-hours authorization и delivery status обслуживаются Notifications Store adapter и public API. Отдельное transitional исключение — intent события завершения урока пока вставляется `EnrollmentRepository.Complete` через `enqueueLessonCompletionNotificationDeliveries` в той же pgx-транзакции, что и завершение Learning progress. Это сохраняет атомарность, пока Notifications не получит transaction-aware enqueue port для ambient Learning UoW.
- HTTP/Telegram payloads и исторические DTO отображаются только на inbound boundary; worker-only queue методы доступны из Composition Root, но не монтируются как learner endpoints.

## Переходный слой

adapters/legacy — временные persistence adapters к существующим проверенным репозиториям. Они изолируют прежние SQL реализации от новых Domain/Application/API contracts и сохраняют проверенные row locks, RBAC predicates, RLS scopes, idempotency, audit events и outbox semantics. До отдельного Notifications enqueue port запись lesson-completion event intent остаётся в Learning repository, поскольку должна коммититься атомарно с завершением урока. Следующая архитектурная итерация может заменить эти адаптеры специализированными PostgreSQL adapters и перенести enqueue через ambient transaction без изменения public API и транспорта.
