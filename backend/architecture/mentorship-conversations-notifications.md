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
- Создание student/curator сообщений и их delivery outbox остаётся атомарным в Conversations Store adapter.
- Создание событийных уведомлений и их delivery state остаётся в Notifications Store adapter; worker claim/retry/status обновляются через Notifications public API.
- HTTP/Telegram payloads и исторические DTO отображаются только на inbound boundary; worker-only queue методы доступны из Composition Root, но не монтируются как learner endpoints.

## Переходный слой

adapters/legacy — временные persistence adapters к существующим проверенным репозиториям. Они изолируют прежние SQL реализации от новых Domain/Application/API contracts и сохраняют проверенные row locks, RBAC predicates, RLS scopes, idempotency, audit events и outbox semantics. Следующая архитектурная итерация может заменить эти адаптеры специализированными PostgreSQL адаптерами без изменения public API и транспорта.
