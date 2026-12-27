# TASK 6 — аудит runtime, workers и resilience

**Дата аудита:** 27 декабря 2026 г.  
**Репозиторий:** `Quantum103/Tele_arch`  
**Рабочая ветка:** `audit/task-6-runtime`  
**Финальный runtime code commit:** `be5c7c4d99c7b255ffda176d48698cdae96a0a9b`  
**База аудита:** `705090acc86e75a168b06791a1a599240f0f8c3c`

## 1. Границы и достоверность проверки

В репозитории не существовало единого опубликованного integration commit, являющегося потомком одновременно TASK 3 и TASK 4: ветки `audit/task-3-service-contracts` и `audit/task-4-public-api` разошлись от общего audit-base. Для выполнения задачи создан отдельный merge-base `705090a` с двумя родителями:

- TASK 3: `0813e952c231b3469dfd1a2e99928c76ccf7d2b3`
- TASK 4: `d2eddd4f35ea072121c6db9afd9ce0e8622c3bc8`

Конфликт одного тестового файла DOCX Import был разрешён объединением независимых тест-кейсов. Существующие task-ветки не переписывались.

**Важно о runtime-статусе:** проведена статическая проверка исходников, конфигураций, Dockerfiles, Compose и GitHub Actions metadata. Новые Go-тесты добавлены, но в этой сессии локально не запускались: доступного checkout/runtime-окружения с Go toolchain и зависимостями не было. GitHub Actions для итогового SHA также не дошли до выполнения шагов: jobs завершились с `failure`, но у них `steps=null` и `logs_url=null`; скачать логи невозможно (GitHub возвращает `BlobNotFound`). Поэтому это **не подтверждённый результат сборки или тестов** и не основание утверждать, что сами тесты упали. Причина pre-step отказа по доступным данным не установлена.

## 2. Application lifecycle

Проверены семь исполняемых Go entrypoint’ов:

| Процесс | Startup и зависимости | Shutdown / результат |
|---|---|---|
| Auth Service | Конфигурация; Redis-клиент; PostgreSQL pool, если задан; readiness проверяет DB, роль и grants, Redis и обязательные настройки | Общий HTTP runner выполняет bounded shutdown; добавлена явная очистка DB/Redis при ошибке сервера перед `os.Exit(1)` |
| Gateway | Конфигурация upstream; HTTP reverse proxy; health probes для downstream-сервисов | Сигнальный shutdown с ограниченным ожиданием; upstream transport теперь ограничен по времени и числу соединений |
| Lessons Service | Конфигурация; PostgreSQL; Auth/User/Notifications HTTP clients; readiness проверяет зависимости | Shared HTTP runner, затем закрытие DB pool через defer |
| User Service | Startup context 15s; runtime/system PostgreSQL pools; legacy referral backfill под deadline 15s; сервисные клиенты | Shutdown 15s; активные hijacked WebSocket теперь закрываются синхронно до HTTP shutdown; DB pools закрываются при ошибке |
| DOCX Import | Конфигурация; Redis; Auth/Lessons clients; readiness проверяет все обязательные зависимости | Shared HTTP runner; при неожиданной ошибке HTTP server Redis явно закрывается перед `os.Exit(1)` |
| Lessons Bot | Конфигурация; User/Lessons clients; Telegram API; bounded update workers и delivery worker | Main теперь возвращает ошибку при неожиданной остановке компонента; общий shutdown budget 25s |
| Notifications Bot | Конфигурация; User/Conversations clients; Telegram API; два outbox workers | Main теперь возвращает ошибку при неожиданной остановке компонента; bounded ожидание всех goroutines 25s |

Healthcheck executable в `deploy/healthcheck` проверен отдельно: он ограничивает HTTP probe контекстом 2s и возвращает ненулевой exit code на неуспешном ответе.

### Исправленные lifecycle-проблемы

1. Оба Telegram Bot процесса ранее могли завершиться с нулевым кодом после неожиданного выхода фонового компонента. Оба entrypoint переписаны на `run() error`, а ошибка теперь доходит до `main`, где процесс завершается с кодом 1.
2. Notifications Bot ранее ожидал `WaitGroup` без срока. Добавлен общий shutdown budget 25s.
3. Lessons Bot worker pool раньше мог ждать `p.done` бесконечно после отмены. Принятая работа сначала дренируется; после deadline workers получают cancellation, а ожидание cooperative handlers ограничено дополнительной секундой.
4. User Service использует WebSocket для событий диалогов. `http.Server.Shutdown` не управляет hijacked connections. Добавлен реестр соединений и callback закрытия; callback вызывается синхронно перед shutdown. Для WebSocket write, ping и повторной проверки сессии заданы отдельные deadlines. Общий `WriteTimeout` отключён для этого процесса, чтобы не обрывать постоянное соединение фиксированным сроком.
5. В Auth и DOCX Import закрытие Redis/DB при ошибке сервера вынесено до `os.Exit(1)`, поскольку `os.Exit` пропускает deferred cleanup.

## 3. Timeouts

| Участок | Проверенное ограничение |
|---|---|
| Shared HTTP server | ReadHeader 5s, Read 60s, Idle 60s, graceful shutdown 10s; глобальный WriteTimeout не применяется для streaming/upgrade handlers |
| User Service HTTP | Read и header deadlines задаются конфигурацией; Idle задаётся конфигурацией; WebSocket writes/pings 10s, auth recheck 5s; shutdown 15s |
| Gateway upstream | Dial 5s, TLS handshake 5s, response headers 30s; ограниченный connection pool; общий client timeout намеренно не ставится, чтобы не обрывать WebSocket/SSE-подобные долгие ответы после заголовков |
| Auth Redis | Dial 3s, read/write/pool 2s, до 2 повторов команды |
| DOCX Redis | Dial 3s, read/write/pool 2s; `MaxRetries=-1` отключает автоматические повторы одной команды |
| PostgreSQL | Auth connect timeout 5s; User Service config connect timeout и startup context 15s; Lessons проверяет ping под context 5s |
| Bot → внутренние сервисы | Lessons Bot использует timeout конфигурации (fallback 10s); Notifications Bot — 15s |
| Telegram API | Обычные вызовы 10s; callback answer 3s; long polling ограничен длительностью poll + 5s |
| Worker execution | Lessons Bot update handler — 60s; delivery/outbox вызовы используют deadline клиента и контекст worker |

Shared HTTP runner увеличивает ReadTimeout с 15s до 60s: короткий общий лимит мог прерывать загрузку крупного DOCX, тогда как заголовки по-прежнему ограничены 5s.

## 4. Health checks

- **Liveness** независим от внешних зависимостей: временный отказ PostgreSQL, Redis или Telegram не должен приводить к рестарту живого процесса.
- **Readiness** отражает доступность обязательных зависимостей каждого сервиса и использует bounded context.
- Auth проверяет наличие обязательных настроек, DB role `bible_runtime` без superuser/BYPASSRLS, схему/grants и Redis.
- Gateway проверяет upstream readiness. User Service проверяет обе DB pools и Auth. Lessons проверяет БД и downstream dependencies. DOCX Import проверяет Redis, Auth и Lessons.
- Lessons Bot теперь проверяет User, Lessons и Telegram API. Notifications Bot проверяет Telegram, User и Conversations.
- Docker healthcheck бизнес-сервисов использует readiness; оба bot-контейнера используют liveness. Это не позволяет кратковременной недоступности Telegram вызывать restart-loop. Если оркестратору требуется отдельно выводить боты из трафика/операционной готовности, readiness endpoint нужно использовать как отдельную probe.
- Отдельного `/health/startup` endpoint нет. В Compose startup grace обеспечивается Docker HEALTHCHECK `start-period`; отдельный Kubernetes Startup Probe в конфигурации не найден.

## 5. Redis

Фактические Redis-зависимости в проверенных entrypoint’ах:

- **Auth Service:** server-side Mini App sessions, login throttling, Mini App request rate limiter, sensitive-action limiter.
- **DOCX Import:** shared Redis rate limiter.
- **User Service, Lessons Service и оба Telegram Bot процесса:** прямой Redis dependency не обнаружен; для durable queues и update receipts используются PostgreSQL-owned данные/HTTP contracts.

Поведение при outage:
- Redis-backed limiters возвращают ошибку; Auth не должен разрешать запрос при недоступности limiter (fail-closed).
- DOCX Import не должен пропускать запрос без успешной проверки rate limit.
- go-redis восстанавливает соединение при следующих операциях; лимит повтора одной операции конечен. Для DOCX автоматические retries команды выключены.
- Redis используется не как единственное хранилище Telegram outbox. Очереди и receipts находятся в PostgreSQL, поэтому Redis outage не удаляет уже записанные сообщения.
- Отдельный прикладной cache/Redis queue для Bot workers не обнаружен.

## 6. Background workers и доставка

### Lessons Bot
- Update pool имеет фиксированное число workers и ограниченные FIFO queues; обработка сообщений одного чата сериализована.
- Для update есть execution timeout. При ошибке/cancellation offset не должен подтверждать необработанный update.
- User Service предоставляет долговременные Telegram update receipts (claim / mark processed / release). Повторно доставленный уже обработанный update подтверждается без повторного выполнения бизнес-действия.
- Student delivery использует PostgreSQL outbox/lease, ограниченные попытки и backoff.

### Notifications Bot
- Два независимых worker loop обрабатывают staff-event и conversation-delivery outbox.
- Перед отправкой выполняется повторная авторизация delivery; лизинг/attempt count и terminal failure state хранятся на стороне owner service.
- Повторные попытки ограничены; backoff конечен. Необрабатываемые окончательно записи переводятся в terminal failed state. Отдельная инфраструктура DLQ не обнаружена.
- Ранее завершение worker context могло отменить запрос фиксации результата сразу после успешного Telegram send. Теперь завершение/ошибка outbox сохраняется отдельным context с deadline 5s. Это снижает вероятность повторной отправки из-за гонки shutdown с фиксацией результата.

### Доставка и дубликаты — оставшееся ограничение

Семантика Telegram delivery остаётся **at-least-once**, не exactly-once. Если Telegram фактически принял сообщение, но клиент получил сетевой timeout/разрыв до получения ответа, worker не может надёжно узнать результат; после истечения lease возможна повторная отправка. API Telegram не предоставляет общий idempotency key для `sendMessage`. Исправление уменьшает окно дубля при shutdown, но полностью исключить неопределённый исход сетевого вызова нельзя.

## 7. Telegram Bots

Оба бота используют polling, а не webhook. Проверены:
- обязательные Telegram token и service configuration;
- startup Bot API handshake и удаление webhook без удаления pending updates;
- long-poll timeout и cancellation;
- ограниченные HTTP/service client timeouts;
- reconnect/backoff на временные ошибки;
- fatal handling авторизационных ошибок;
- update deduplication через durable receipt;
- независимые процессы/контейнеры: падение одного Bot не завершает остальные бизнес-сервисы.

Для Notifications Bot добавлен тест, подтверждающий, что ошибка Telegram HTTP 500 возвращается, а bot token не попадает в текст ошибки. Для Telegram client также добавлена проверка соблюдения caller deadline.

## 8. Observability и sensitive data

- В entrypoint’ах используются JSON structured logs через `log/slog`; логируются ошибки с контекстом операции/компонента и идентификаторами delivery там, где это предусмотрено.
- Telegram API клиент не формирует ошибки с полным URL Bot API; redirect отключён. В тесте проверяется, что token не попадает в ошибку.
- В просмотренных runtime paths не найдено намеренного логирования password, cookie или session token.
- Единого сквозного request ID/correlation ID propagation для всех межсервисных HTTP вызовов не обнаружено.
- Prometheus/OpenTelemetry metrics и централизованные tracing spans в проверенной runtime-обвязке не обнаружены.

## 9. Failure tests

Добавлены тесты (все **добавлены, но не были исполнены** в этой среде):

| Файл | Сценарий |
|---|---|
| `auth-service/internal/httpapi/redis_failure_test.go` | Redis unavailable; rate limiters fail-closed |
| `auth-service/internal/repo/persistence_failure_test.go` | DB transaction не может начаться; repository возвращает DB unavailable |
| `gateway/internal/handlers/proxy_resilience_test.go` | upstream header timeout; upstream HTTP 500; transport timeout/pool bounds |
| `lessons/internal/database/postgres_failure_test.go` | PostgreSQL недоступен при открытии pool |
| `lessons_bot/internal/handlers/worker_pool_resilience_test.go` | Worker cancellation при истечении shutdown deadline; update не подтверждается |
| `notifications_bot/internal/service/worker_shutdown_test.go` | Успешный Telegram send и одновременная отмена worker context; outbox completion сохраняется |
| `notifications_bot/internal/telegram/api_failure_test.go` | Telegram HTTP 500; caller deadline; token не утечёт в ошибку |
| `shared/pkg/servicehttp/health_test.go` | Liveness независим от dependency failure; readiness без check возвращает not-ready |
| `shared/pkg/servicehttp/run_test.go` | HTTP runner завершается после отмены родительского context |
| `user-service/internal/database/postgres_failure_test.go` | User DB startup fail при недоступном PostgreSQL |
| `user-service/internal/httpapi/websocket_shutdown_test.go` | Shutdown закрывает hijacked WebSocket connection |

Дополнительно в существующих тестах Notifications Bot уже имеется проверка повторного Telegram update: ранее обработанное событие не выполняет действие повторно.

**Не добавлен полноценный end-to-end test с реальным PostgreSQL/Redis/Telegram, chaos test сетевого разделения или тест восстановления целого Compose stack.** Это требуется сделать в CI/интеграционном окружении перед production.

## 10. CI и фактическое исполнение

Для итогового SHA `be5c7c4d99c7b255ffda176d48698cdae96a0a9b` GitHub создал три workflow run:

- Go modules: run `52162756028`
- Container validation: run `52162755997`
- Frontend build: run `52162756011`

Все три завершились с `failure`. Для Go jobs и Container validation API GitHub возвращает `steps=null`, `logs_url=null`; получение логов возвращает `BlobNotFound`. Аналогичное поведение наблюдалось и на предшествующих commits этой ветки, причём jobs завершались за несколько секунд. Следовательно, доступные данные говорят об остановке до выполнения шагов workflow, а не о конкретной ошибке Go compile/test. Точная причина не установлена.

Ссылки:
- [Go modules workflow](https://github.com/Quantum103/Tele_arch/actions/runs/52162756028)
- [Container validation workflow](https://github.com/Quantum103/Tele_arch/actions/runs/52162755997)
- [Frontend build workflow](https://github.com/Quantum103/Tele_arch/actions/runs/52162756011)

Локальный `go test`, `go vet`, Docker build/compose startup, runtime DB/Redis outage tests и Telegram sandbox tests в этой сессии не запускались. Не выдавать их за пройденные.

## 11. Остаточные эксплуатационные риски и рекомендации

1. **At-least-once Telegram delivery:** возможны дубли при неопределённом исходе send-запроса или невозможности зафиксировать completion даже после дополнительного 5s context.
2. **Нет end-to-end observability:** внедрить единый request/correlation ID в Gateway и все внутренние HTTP clients; добавить метрики очередей, возраста старейшего outbox item, retries, terminal failures, Telegram API latency/error rate, readiness transitions.
3. **Нет startup probe:** для Kubernetes/похожего orchestrator добавить startup probe или настроить эквивалентный startup grace; readiness ботов сейчас не используется как Docker HEALTHCHECK намеренно.
4. **CI не исполнил jobs:** исправить причину pre-step остановки workflow и получить зелёные Go module build/test, container validation и frontend build.
5. **DB/Redis/Telegram chaos tests:** выполнить интеграционные тесты на реальных ephemeral PostgreSQL/Redis и Telegram mock server, включая restart Compose stack, истечение lease, duplicate receipts, DB outage посреди completion и graceful stop под нагрузкой.
6. **Outbox poison messages:** terminal failed state есть, отдельной DLQ и оперативного replay workflow не обнаружено; нужен мониторинг и контролируемый replay из админского процесса.
7. **User Service readiness:** currently health check гарантирует PostgreSQL и Auth; readiness Lessons downstream проверяется самим Lessons и Gateway, но не каждой функциональной зависимостью User Service. Проверить эту политику на реальных deployment traffic/SLO.

## 12. Git

- Integration audit base: `705090acc86e75a168b06791a1a599240f0f8c3c`
- Рабочая ветка: `audit/task-6-runtime`
- Финальный runtime code commit: `be5c7c4d99c7b255ffda176d48698cdae96a0a9b`
- Runtime-изменения относительно audit base: 23 файла; дополнительно добавлен этот отчёт.
- `main` осталась на `bae95d3a7868ab60f6f4f0269d0dd3423a55deaa`; не изменялась.
- Merge, fixes и runtime audit report находятся только в рабочей ветке.
