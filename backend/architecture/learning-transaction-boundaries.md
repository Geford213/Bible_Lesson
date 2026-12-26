# Learning: границы транзакций и взаимодействие модулей

**Репозиторий:** Geford213/Bible_Lesson  
**Ветка:** refactor/learning-persistence  
**Базовый main HEAD:** c3839fe2c16a438efdec730d2b5c78749049b032  
**Дата снимка:** 24 декабря 2026 года  
**Тип документа:** архитектурное решение и журнал выполненных migration slices; production Composition Root использует новый Learning API для старта/восстановления Course Run и проверки открываемого урока. Ответы, прогресс и curator coordination пока имеют compatibility path до следующих migration slices.

## 1. Резюме решения

Текущий проект является модульным монолитом на одном PostgreSQL database. Learning Domain, Application use cases и Ports, публичный Learning API, атомарный Content Catalog snapshot reader, student-scoped PostgreSQL Unit of Work и Learning CourseRunStore подключены через Production Composition Root. HTTP Mini App и основной Telegram bot используют общий production Learning adapter: создание/восстановление Course Run и проверка последовательного доступа к snapshot lesson идут через новый Learning API. Сценарии ответов, прогресса и curator coordination пока используют совместимый legacy path; он будет удаляться после переноса соответствующих persistence и Mentorship сценариев. Mentorship и Conversations ещё не выделены полностью.

Главная архитектурная проблема не в том, что одна функция содержит много SQL. Проблема в том, что одна бизнес-операция пересекает несколько будущих владельцев данных, а транзакция и её SQL фактически принадлежат legacy-репозиторию. Перенос функций по пакетам без изменения orchestration сохранит связанность и может разрушить атомарность.

Рекомендуется **гибридная модель**:

1. Публичный синхронный API другого модуля используется для чтения и для операций, не требующих общей атомарности. Для Content & Catalog это должен быть API, возвращающий цельный опубликованный снимок курса и точные immutable lesson version IDs.
2. Для критических команд, которые сегодня должны фиксироваться или откатываться целиком в одном PostgreSQL transaction, используется явный Transaction Runner / Unit of Work. У каждой команды один владелец бизнес-операции. Остальные модули выполняют собственные операции над своими таблицами через transaction-aware application ports, а не через прямой чужой SQL.
3. Устойчивые события и outbox применяются для Notifications, Analytics, обновления вторичных read models и других эффектов, для которых допустима eventual consistency. Внешний Telegram API никогда не вызывается внутри бизнес-транзакции.

Это не распределённая транзакция: текущие модули работают с одной PostgreSQL database. Transaction Runner должен выдавать одну транзакцию и один неизменяемый профиль доступа на весь сценарий. Он не должен открывать отдельную транзакцию внутри каждого модуля.

Для текущих бизнес-инвариантов не рекомендуется переводить автоматическое назначение куратора при старте curator-mode курса на независимые асинхронные команды: сейчас отсутствие куратора отклоняет старт без записи прохождения, а курс, назначение и связанные данные фиксируются атомарно. Асинхронный вариант изменил бы эту семантику на отложенное назначение и потребовал бы отдельного продуктового решения.

## 2. Объём и исходное состояние

Проверены фактические реализации на актуальном main, а не только файлы, названные в исходной задаче. В частности, проверены:

- legacy Learning service и repository: course runs, lesson enrollments, answers, progress, curator queue и reviews;
- назначение, передача и снятие куратора;
- Conversation repositories/services и жизненный цикл сообщения;
- обе очереди Telegram delivery, worker-ы, lease, retry и уникальные ограничения;
- Content Catalog public API и его PostgreSQL adapter;
- Identity & Access API, application services, PostgreSQL adapters и права ролей;
- migrations 000001, 000007–000012, 000017–000020, 000025–000027, 000030–000032, 000035–000039, 000041–000045;
- связанные repository integration tests, service tests и Telegram worker tests.

### 2.1. Насколько реально выделен Learning

На базовом main HEAD c3839fe уже присутствуют backend/internal/modules/learning/domain, application и ports:

- CourseRun, CourseRunState, CourseRunLesson и CourseRunSnapshot;
- типизированные CourseRunID, StudentID, CourseID, LessonID и LessonVersionID;
- CourseModePolicy, применяемая только при создании нового запуска;
- StartCourseRunService для создания/восстановления course run;
- OpenCourseRunLessonService для открытия урока по сохранённому snapshot с последовательным доступом;
- StudentUnitOfWork, ActiveStudentReader, StudentAccessChecker, CourseModePolicyReader, PublishedCourseSnapshotReader, CourseCoordinatorAssigner и CourseRunStore.

Application проверяет ученика до транзакции и повторно под student lock, ищет существующие/paused/superseded запуски, читает published snapshot до write UoW и повторно проверяет состояние внутри UoW. Unit tests проверяют транзакционные границы, rollback при отсутствии куратора, восстановление исходного режима/snapshot и последовательное открытие уроков.

В рабочей ветке refactor/learning-public-api добавлены:
- публичный in-process Learning API с DTO для StartCourseRun и GetOpenableCourseRunLesson;
- стабильная публичная error vocabulary;
- адаптер learning/adapters/contentcatalog, который переводит Content Catalog CourseRunSnapshot в Learning Domain-типы через публичный API.

В текущей ветке refactor/learning-persistence добавлены:
- общий opaque transaction context в platform/postgres, без экспорта Commit/Begin/Rollback для модульных потребителей;
- StudentUnitOfWork, который открывает одну runtime transaction, устанавливает transaction-local RLS identity и откатывает все изменения при ошибке callback;
- Learning CourseRunStore для course_enrollments, course_enrollment_lessons и lesson_enrollments status reads;
- standalone student-scoped reads и обязательный ambient transaction для write methods;
- integration tests с RUNTIME_DATABASE_URL для round-trip snapshot, resume, run_number, RLS ownership, nested UoW rejection и rollback после snapshot FK failure.

В рабочей ветке реализованы transaction-aware Identity StudentAccess/ActiveStudentReader и Referrals CourseModePolicyReader. Production Composition Root строит Learning Application и подключает его к HTTP Mini App и Telegram через общий адаптер. Mentorship coordinator adapter пока не реализован: новые AI-mode course-run сценарии проходят через Learning UoW, а curator-mode orchestration временно делегируется прежнему атомарному сервису после rollback нового UoW. Прямой SQL к чужим таблицам в новые Learning adapters не добавляется. Остальные Learning production-сценарии пока используют:

- backend/internal/service/learning*.go;
- backend/internal/service/curator_learning.go;
- backend/internal/repository/course_enrollment*.go;
- backend/internal/repository/enrollment.go;
- backend/internal/repository/submission.go;
- backend/internal/repository/progress.go;
- backend/internal/repository/answer.go;
- backend/internal/repository/curator_*.go.

Новый Learning Domain/Application и PostgreSQL adapters теперь владеют production-путём для lesson enrollments, текущего прогресса, ответов, вариантов ответа, попыток и навигации по вопросам. StudentLearning API получает вопросы только через Content Catalog и отдаёт learner-safe DTO: correctness, expected answer, rubric, provider/model, duration/error и приватные данные проверяющего не раскрываются. Все learner writes выполняются через student-scoped Unit of Work; повторная отправка защищена idempotency key, а навигация сериализуется блокировкой enrollment и обрабатывает stale callbacks. История попыток ограничивается учеником, enrollment, вопросом и exact lesson version. Trusted grading transitions (`pending/running -> completed/failed`) отделены в самостоятельный порт и PostgreSQL adapter на `bible_system` pool; он не доступен через learner HTTP API. Production Completion остаётся legacy намеренно: старый сервис атомарно создаёт Notifications intent; curator coordination/reviews и связанные Mentorship read models также остаются legacy до следующего этапа.

### 2.2. Уже существующие модульные границы

**Identity & Access** имеет domain/application/ports/adapters/api и Composition Root в cmd/api/identity_access.go. Публичный API разделяет StudentIdentity, StudentSessions, StaffAccounts, StaffRoles, StaffMFA и StaffAudit. Mini App sessions хранятся через Redis adapter.

**Content & Catalog** имеет domain/application/ports/adapters/api. Composition Root создаёт Catalog и LearningContent фасады. Публичный LearningContent API возвращает опубликованные course lessons с lesson/version IDs и позволяет читать точную published или archived версию урока и её вопросы.

**Referrals** теперь имеет минимальный самостоятельный policy boundary: Domain value, Application service, public API и transaction-aware PostgreSQL reader для student course-mode override. Управление referral links и назначением куратора пока остаётся в legacy StaffReferralService/StaffManagementRepository. Погашение course referral и lesson referral выполняется через отдельный trusted system TransactionRunner: блокировка ученика, проверка HMAC/владельца, Mentorship assignment, Conversations participant/delivery updates, audit и course-mode policy фиксируются в одном Executor. Student-scoped Unit of Work отклоняется, чтобы не переключать runtime transaction на system-права.

**Learning** имеет Domain, Application, Ports, public API, Content Catalog snapshot adapter, transaction-aware Identity/Referrals adapters, student-scoped Unit of Work и PostgreSQL CourseRunStore. Production Composition Root использует новый Learning API для Course Run start/restore и открытия lesson из frozen snapshot. Остальные lesson progress/answer и coordinator flows пока используют legacy compatibility service/repositories.

**Mentorship, Conversations, Notifications и Analytics** ещё не представлены как завершённые самостоятельные модули. Их будущие границы в этом документе являются проектным решением, а не утверждением о существующем коде.

## 3. Фактические транзакционные границы

### 3.1. Старт курса: CourseEnrollmentRepository.Start

Файл: backend/internal/repository/course_enrollment.go.

Путь выполняется на runtime pool. Repository сначала добавляет student RLS identity в context, затем начинает одну транзакцию через scopedPool. Транзакция работает с bible_runtime, а локальные RLS settings устанавливаются через set_config(..., true).

Последовательность:

1. Проверяет входные student/course IDs и mode.
2. Блокирует строку students через FOR UPDATE, читает account_status и course_mode_policy.
3. Отклоняет неактивного ученика.
4. Проверяет уже существующий in_progress/awaiting_curator run. Для того же курса возвращает существующий run; другой курс возвращает ErrActiveCourse с текущим прогрессом.
5. Проверяет paused run и восстанавливает его с сохранённым mode и прежним снимком.
6. Проверяет superseded legacy run и восстанавливает его, не создавая пустой duplicate.
7. Применяет curator_only course mode policy только к новому запуску.
8. Проверяет неразрешённый legacy progress.
9. Через прямой SQL проверяет published course, список course_lessons, наличие published lesson_versions и наличие хотя бы одного lesson_question в каждой версии.
10. Для mode=curator вызывает assignCourseCoordinatorTx.
11. Рассчитывает run_number.
12. Создаёт course_enrollments.
13. Вставляет course_enrollment_lessons с конкретными lesson_version_id и position.
14. Проверяет RowsAffected, загружает progress и делает COMMIT.

Создание course_enrollments и course_enrollment_lessons атомарно. Если вставка snapshot падает, новый course run откатывается. Это покрыто TestCourseEnrollmentStartRollsBackWhenSnapshotInsertFails. После исходного снимка реализации в main также добавлены и проверены test-only изменения cd537489ac36cbf3fb21e1f55f0e84adb5e40f97 и 24dd499272381abbb676f98c79ca183e5d59ffe7: они усиливают проверку RLS на прямые UPDATE/INSERT чужих student_answers и answer_attempts; последний commit исправляет тестовые INSERT так, чтобы проверка не зависела от чтения чужого student row в runtime scope.

**Кто проверяет состояние ученика:** legacy LearningService выполняет предварительную проверку через StudentService; CourseEnrollmentRepository повторно проверяет account_status под блокировкой строки в транзакции. Вторичная проверка важна: предварительная service-проверка сама по себе не защищает от конкурентной деактивации.

**Кто читает опубликованный контент:** в production-пути Start фактически сам CourseEnrollmentRepository, прямым SQL к courses, course_lessons, lesson_versions и lesson_questions. Это обход Content Catalog public API.

**Кто создаёт прохождение и снимок:** CourseEnrollmentRepository в своей runtime transaction.

**Кто назначает куратора:** Start вызывает assignCourseCoordinatorTx из conversations.go, затем assignStudentCuratorTx. Это не публичный API Mentorship: это вызов функции из того же legacy repository package.

### 3.2. Автоматическое назначение куратора

Файлы: backend/internal/repository/conversations.go и staff_assignments.go.

ensureCoordinatorAssignedTx требует, чтобы строка ученика уже была заблокирована вызывающей транзакцией.

1. Проверяет текущее назначение через currentCuratorTx.
2. Если назначение отсутствует, берёт pg_advisory_xact_lock с ключом student_curator_assignments:automatic_least_loaded. Lock принадлежит исходной транзакции и удерживается до её commit/rollback.
3. Через отдельный systemPool выбирает активного staff с curator role, сортируя по числу активных назначений и затем по staff.id.
4. В исходной runtime transaction повторно проверяет active account и curator role и блокирует выбранные staff/role_assignment.
5. При изменении кандидата исключает его и повторяет выбор.
6. Вызывает assignStudentCuratorTx в исходной транзакции.

Разделение пулов здесь намеренное:

- runtime transaction выполняет student-scoped изменения и удерживает advisory lock;
- bible_system используется для глобального чтения нагрузки по всем ученикам;
- изменения student_curator_assignments и зависимых student/conversation данных выполняются в исходной транзакции.

Не следует заменять это двумя независимыми committed API-вызовами: тогда advisory lock перестанет сериализовать выбор до фиксации назначения.

Обнаружено ограничение: глобальный advisory lock используется автоматическим распределением, но ручной AssignStudentCurator не берёт тот же lock. Поэтому ручное назначение может изменить нагрузку параллельно с выбором наименее загруженного кандидата. Уникальный индекс гарантирует не более одного активного назначения на ученика, но не гарантирует строго минимальную нагрузку при одновременных ручных и автоматических изменениях.

### 3.3. Ручное назначение, передача и снятие куратора

Файл: backend/internal/repository/staff_assignments.go.

AssignStudentCurator использует system pool и одну транзакцию:

- проверяет actor administrator role и active staff account;
- блокирует student;
- проверяет active status назначаемого staff и curator role;
- блокирует прежнее активное назначение;
- завершает прежнюю запись student_curator_assignments;
- создаёт новое назначение;
- обновляет curator_staff_id в active conversations;
- создаёт диалог, если его нет, и добавляет student participant;
- закрывает участие старых кураторов, добавляет нового;
- создаёт conversation_message_reads для нового участника;
- обновляет last_read_at;
- обновляет curator_staff_id/status в curator-mode course_enrollments;
- записывает audit_events;
- перенаправляет незавершённые conversation_message_deliveries;
- обновляет curator_staff_id в conversation_response_waits;
- перенаправляет reminder deliveries и создаёт curator_transfer delivery.

Все перечисленные операции проходят в одном system transaction. При ошибке вставки участника или другой операции вся передача откатывается. Это покрыто TestAssignStudentCuratorRollsBackEntireTransferWhenPostgresInsertFails.

EndStudentCuratorAssignment также выполняет одну system transaction. Она завершает активную запись назначения, снимает куратора с активных диалогов, переводит in_progress curator-mode course runs в awaiting_curator, закрывает участие прежнего куратора, обновляет audit_events и снимает ответственного/переводит в ожидание незавершённые reminder deliveries.

Фактическая семантика такова: Mentorship assignment является источником истины, а course_enrollments и conversations содержат синхронизируемые ссылки/проекции текущего ответственного.

### 3.4. Создание и изменение диалогов

Файлы: conversations.go, conversation_messages.go, conversation_modes.go, conversation_reads.go, conversation_history.go и service/conversations*.go.

- Student get-or-create и student message работают через runtime pool с student RLS.
- Curator read/create paths и SendCuratorMessage используют system scope.
- getOrCreateConversationTx читает текущее назначение, создаёт active conversation при отсутствии, синхронизирует participants и assigned_curator_staff_id.
- CreateStudentMessage проверяет Telegram ID ученика, вызывает assignSupportCoordinatorTx, получает/создаёт conversation, вставляет message и delivery intent.
- CreateStudentMiniAppMessage делает то же для Mini App; client_message_id обеспечивает идемпотентность.
- SendCuratorMessage вставляет сообщение и Telegram delivery, закрывает незавершённый response wait и отменяет связанные напоминания/эскалации.

Создание student message и намерения его доставки фиксируется одной транзакцией. TestConversationMessageAndDeliveryRollbackTogether проверяет rollback сообщения вместе с delivery task.

Conversations сейчас зависит от Mentorship: создание student message может автоматически назначить support curator через ensureCoordinatorAssignedTx. Обратная зависимость также существует: смена куратора в staff_assignments изменяет таблицы Conversations.

### 3.5. Отправка ответа куратором и ручная проверка

Файл: backend/internal/repository/curator_reviews.go.

ReviewAttempt использует system transaction:

1. Находит student/course run по attempt ID.
2. Делает предварительную проверку доступа до блокировки student, чтобы неавторизованный curator не мог блокировать чужую строку по угаданному ID.
3. Блокирует student.
4. Повторно блокирует attempt, lesson enrollment и course enrollment.
5. Повторно проверяет mode=curator, active assignment, curator_staff_id и права staff.
6. Возвращает сохранённое решение при идентичном повторе; другое решение/feedback для той же попытки даёт ErrConflict.
7. Создаёт answer_attempt_reviews и audit_events.
8. Для needs_revision создаёт сообщение Conversations через createCuratorMessageTx в той же транзакции.
9. Для approval вызывает completeCuratorLessonAndCourseTx, который обновляет lesson/course statuses и записывает audit_events.
10. Делает COMMIT.

Таким образом, решение, бизнес-аудит, completion и сообщение обратной связи откатываются вместе.

ApproveLesson в service/curator_learning.go — не одна транзакция. Метод получает список ответов и вызывает ReviewAttempt для каждой pending попытки отдельно. При ошибке возвращает уже одобренное количество. Это частично атомарный workflow по определению текущего кода, и это поведение нельзя случайно изменить при переносе.

### 3.6. Ответы и завершение урока

Файлы: submission.go, progress.go, enrollment.go, learning_answers.go.

**Начало lesson enrollment.** EnrollmentRepository.Start использует runtime transaction, блокирует course_enrollment при course run, проверяет snapshot lesson/version/mode/status и создаёт lesson_enrollments. Для legacy без course run проверяет published lesson_version.

**Отправка ответа.** AnswerRepository.Submit использует runtime transaction. Она блокирует lesson enrollment, проверяет course run и frozen lesson/version, валидирует question type/options, сохраняет student_answers, заменяет answer option links, обновляет lesson progress, создаёт answer_attempts и answer_attempt_options. При наличии idempotency UUID повтор возвращает прежнюю попытку. Все изменения фиксируются одной транзакцией.

При этом service SubmitAnswer сначала читает Student, enrollment и question content, валидирует payload, а потом вызывает repository Submit. Это несколько отдельных чтений до транзакции записи. Внутри repository повторно проверяются состояние enrollment/course и принадлежность question/options, поэтому критические инварианты не полагаются только на предварительную проверку service.

**Отправка урока.** EnrollmentRepository.Complete использует runtime transaction, блокирует lesson enrollment и course enrollment, проверяет наличие всех ответов, отмечает lesson completed и при выполнении условий может отметить course completed. Затем в той же транзакции вызывает enqueueLessonCompletionNotificationDeliveries.

Это событие создаётся в момент отправки/завершения учеником урока, а не после одобрения ответов куратором. В curator-mode урок после отправки может иметь completed status при наличии pending attempts; ручное решение куратора фиксируется позже через ReviewAttempt.

### 3.7. Notifications: фактические устойчивые очереди

Сейчас есть два разных durable delivery контура.

**conversation_message_deliveries** — сообщения ученика/куратора, Telegram delivery, transfer notifications, reminder_4h, reminder_24h, admin escalation и unread reminders. Producers находятся в Conversation и Staff Management legacy repositories. Worker — backend/internal/telegrambot/delivery_worker.go. ClaimDueDelivery выбирает одну задачу с FOR UPDATE SKIP LOCKED, ставит processing, увеличивает attempt_count и locked_at. Истёкший lease позволяет повторно захватить processing. Worker ограничивает попытки, обрабатывает постоянные и временные ошибки, учитывает Telegram retry-after и актуальность адресата. После отправки MarkDeliverySent обновляет delivery state и связанные reminders.

**staff_event_notification_deliveries** — уведомления отдельного staff notification bot о student_lesson_completed и student_message_received. Таблица создана миграцией 000042. Producers:
- progress.go при Complete урока;
- conversation_messages.go при создании сообщения ученика.

Уникальные partial indexes ограничивают дубликаты по lesson_enrollment_id + recipient_staff_id или message_id + recipient_staff_id. ClaimDueStaffEventNotification использует CTE + FOR UPDATE SKIP LOCKED, processing lease и attempt_count. Worker поддерживает retry, defer, quiet hours, проверку актуального получателя и отмену уведомления, если сообщение уже прочитано.

Оба контура обеспечивают durable intent и повторные попытки, но не exactly-once внешнюю отправку. Если Telegram принял сообщение, а приложение упало до MarkDeliverySent/MarkStaffEventNotificationSent, истёкший lease допускает повторную отправку. Это at-least-once с возможными дублями на границе внешнего API.

**Не является outbox:** ConversationEventHub — in-memory сигнал для обновления интерфейса. Он буферизует уведомления subscribers, но не сохраняет события в PostgreSQL, не имеет replay и исчезает при рестарте.

**Нет единого generic domain-event outbox:** два текущих delivery queue — устойчивые очереди конкретных уведомлений/доставок, а не универсальный журнал бизнес-событий для будущих модулей.

### 3.8. Identity & Access и роли PostgreSQL

Identity & Access PostgreSQL adapters для staff auth, staff credentials, staff accounts/roles/MFA и audit используют system pool; StudentIdentity получает runtime и system pools; Mini App sessions работают через Redis adapter. Public API не предоставляет Learning-прогресс или назначение куратора.

Но остаточная legacy-связность есть:
- application_services.go по-прежнему создаёт legacy StudentRepository/StudentService и передаёт StudentService в LearningService;
- CourseEnrollmentRepository напрямую читает students.account_status;
- Mentorship/Conversations repositories напрямую читают staff_accounts, staff_roles и staff_role_assignments;
- staff Telegram linking service и staff_telegram_link_tokens ещё находятся в legacy repository/service слое, а не в Identity Access module.

Identity Access уже владеет идентичностью и учётными записями, но его публичные контракты ещё не дают всем будущим модулям необходимого набора транзакционных capability/authorization checks.

## 4. Прямые обращения Learning к Content Catalog

Переход на Content Catalog public API выполнен только частично.

Найденные прямые SQL-переходы:

| Legacy файл | Content Catalog таблицы, к которым обращается Learning |
|---|---|
| course_enrollment.go | courses, course_lessons, lesson_versions, lesson_questions |
| course_enrollment_progress.go | courses, lesson_versions, lesson_questions |
| enrollment.go | lesson_versions |
| submission.go | lesson_questions, lesson_versions, question_options |
| curator_answers.go | lesson_questions, question_options |
| curator_review_queue.go | courses, lesson_versions, lesson_questions |
| curator_reviews.go | lesson_questions |

Это означает, что Learning пока не может считаться изолированным от приватной persistence Content Catalog, даже несмотря на существование learningContentAdapter и LearningContent API.

### 4.1. Снимок опубликованного курса

Content Catalog public LearningContent уже предоставляет:
- GetPublishedCourseByID;
- ListPublishedCourseLessons;
- GetLessonVersionByID;
- ListQuestionsForVersion.

В рабочей ветке дополнительно реализован CourseRunSnapshotReader.GetPublishedCourseRunSnapshot: он возвращает course identity и полный упорядоченный список lesson ID, immutable lesson_version ID, position и question count из одного PostgreSQL statement. В Learning добавлен adapter, который потребляет только этот публичный API.

Точный archived lesson version разрешено читать, чтобы старый course run продолжал видеть тот же контент. Это правильная основа для immutable snapshots.

Но текущий PostgreSQL ListPublishedCourseLessons сначала вызывает GetPublishedCourseByID, а затем отдельным запросом читает course lessons. Эти запросы не объединены общей read-only transaction/snapshot. При конкурентной публикации или изменении состава курса два чтения могут увидеть разные committed состояния.

В CourseEnrollmentRepository.Start проблема другая: count/readiness проверка опубликованных уроков и последующая вставка snapshot — два отдельных SELECT внутри default READ COMMITTED transaction. Строка student блокируется, но course/curriculum/version rows не фиксируются общим snapshot lock. Поэтому публикация/состав курса могут измениться между проверкой и INSERT SELECT. Число строк может совпасть, но конкретные version IDs могут отличаться от тех, по которым выполнялась readiness-проверка.

Атомарная граница для создания нового course run теперь реализована как GetPublishedCourseRunSnapshot. PostgreSQL adapter читает course и опубликованные lesson versions одним statement в одном MVCC snapshot; DTO возвращает точные lesson_version IDs, position и question count. Learning adapter проверяет целостность DTO и передаёт typed lesson/version IDs в Domain. Последующие reads должны выполняться по exact version ID; archived versions остаются доступны. Learning не выбирает latest published version самостоятельно.

В текущем DTO нет отдельного course revision token. Контракт гарантирует согласованный snapshot чтения, но не постоянный version ID всего состава курса.

## 5. Владение бизнес-данными

В таблице ниже указан целевой логический владелец. Физические FK между таблицами модулей могут временно оставаться в общей PostgreSQL schema, но чтение/запись чужих таблиц должно происходить только через согласованный модульный контракт.

| Бизнес-данные / таблицы | Целевой владелец | Ограничения взаимодействия |
|---|---|---|
| student identity, Telegram identity, account_status/profile | Identity & Access | Learning получает student ID/status через API; не владеет аккаунтом |
| staff_accounts, staff_roles, staff_role_assignments, staff_sessions, MFA, staff auth credentials | Identity & Access | Mentorship проверяет active curator/staff permission через публичный API |
| Mini App sessions, Telegram initData/replay | Identity & Access | Другие модули получают verified identity/session context |
| staff Telegram linking tokens и account Telegram binding | Identity & Access | Сейчас часть linking реализована legacy service; требует миграции |
| courses, course_categories, lessons, course_lessons | Content & Catalog | Learning только читает опубликованный snapshot через API |
| lesson_versions, questions/options/criteria/mistakes/passages | Content & Catalog | Learning/Curator Learning читают exact version через LearningContent API |
| course_enrollments, course_enrollment_lessons | Learning | Curator ID — внешний reference/projection, не источник назначения |
| lesson_enrollments, student_answers/options, answer_attempts/options | Learning | Ученические записи защищены RLS; AI attempt evaluation принадлежит Learning application |
| answer_attempt_reviews, completion state | Learning | Reviewer staff ID — identity reference; проверка назначения — Mentorship capability |
| ai_operations | Learning (операционные данные оценки) | Analytics читает события/проекции, не пишет в эту таблицу |
| student_curator_assignments и история assignment | Mentorship | Единственный source of truth текущего назначения и его истории |
| выбор наименее загруженного curator, правила eligibility, transfer/end | Mentorship | Identity подтверждает роль/active staff; Mentorship владеет policy |
| conversations, conversation_participants, conversation_messages, conversation_message_reads | Conversations | Mentorship сообщает о смене assignee через контракт; не пишет чужой SQL |
| conversation_response_waits | Conversations | Это бизнес-состояние ожидания ответа; Notifications получает его команды/события |
| student_chat_modes | Conversations либо отдельная interaction preference область | Сейчас меняется ConversationRepository; принадлежность lesson_mode_enabled требует уточнения |
| conversation_message_deliveries | Notifications | Сейчас очередь тесно связана с Conversations; после выделения Notifications владеет delivery lifecycle |
| staff_event_notification_deliveries, staff_notification_preferences | Notifications | Бизнес-модули создают durable notification intent в своей транзакции |
| student_course_mode_policies | Referrals | Sparse override: curator_only; отсутствие строки означает choice. Runtime имеет только SELECT; запись выполняется referral TransactionRunner под system role |
| staff_label на students | Mentorship/Staff CRM — решение открыто | Сейчас изменяется StaffManagementRepository; не является identity profile |
| generic audit_events | Cross-cutting audit writer / producer-owned append contract | Сейчас записи создают Learning, Mentorship и Identity legacy adapters |
| staff_audit_events | Identity & Access | Отдельный аудит аутентификации/административных действий; не путать с generic audit_events |
| Analytics read models | Analytics | Строятся асинхронно из versioned domain events; не являются владельцами source tables |

### 5.1. Денормализованные ссылки curator

Сейчас source of truth — student_curator_assignments. course_enrollments.curator_staff_id и conversations.assigned_curator_staff_id синхронизируются при transfer/end.

Это необходимо явно оформить как projections/external references. Не допускается считать все три поля независимыми источниками истины.

Целевое решение:
- Mentorship владеет assignment и его историей;
- Learning хранит только необходимую ссылку/проекцию на назначение, используемую для routing/review, обновляемую через contract;
- Conversations хранит свой assigned participant/reference, обновляемый своим API;
- текущий доступ к ученику определяется Mentorship API и Identity authorization, а не старым curator_staff_id без проверки актуального назначения.

В рамках первой миграционной итерации физический столбец curator_staff_id в course_enrollments может временно остаться для совместимости, но его write path должен принадлежать Mentorship application command и быть явно обозначен как проекция.

## 6. Карта взаимодействия будущих модулей

| Инициатор / владелец команды | Получатель | Синхронное взаимодействие | Устойчивое событие |
|---|---|---|---|
| Learning: StartCourse | Identity & Access | проверить активную идентичность в транзакционном контексте | CourseRunStarted после commit |
| Learning: StartCourse | Content & Catalog | получить цельный published course snapshot до write transaction | не требуется для самого чтения |
| Learning: StartCourse (curator mode) | Mentorship | EnsureCourseCoordinator внутри общей UoW | CuratorAssigned для Notifications/Analytics |
| Learning: StartCourse | Conversations | Ensure/Apply curator participant внутри общей UoW через API | ConversationAssignmentChanged |
| Learning: SubmitAnswer / CompleteLesson | Content & Catalog | читать exact question/lesson version | AnswerSubmitted / LessonSubmitted / LessonCompleted — с чёткой семантикой |
| Learning: ReviewAttempt | Mentorship | проверить текущую assignment/eligibility | ReviewRecorded |
| Learning: ReviewAttempt needs_revision | Conversations | создать feedback message внутри той же UoW | ConversationMessageCreated |
| Mentorship: Transfer/End | Identity & Access | проверить actor и target account/roles | AssignmentChanged |
| Mentorship: Transfer/End | Learning | обновить curator reference/status active run через Learning port в общей UoW | AssignmentChanged |
| Mentorship: Transfer/End | Conversations | заменить participants/assignee в общей UoW | AssignmentChanged |
| Conversations: CreateStudentMessage | Mentorship | EnsureSupportCoordinator внутри общей UoW, если продукт требует auto assignment | CuratorAssigned |
| Conversations: CreateStudentMessage | Notifications | записать delivery intent/outbox в той же UoW | ConversationMessageCreated |
| Learning / Mentorship / Conversations | Notifications | durable event/outbox insert, без сетевой отправки | versioned domain events |
| Все бизнес-модули | Analytics | не вызывают Analytics синхронно для записи | события через outbox |
| Identity & Access | Все модули | verified identity и public authorization capabilities | StaffAccountStatusChanged/RoleChanged при необходимости |

Стрелки не означают, что модуль может читать таблицы другого модуля. Контракты должны возвращать DTO/результаты use case, а не repository/domain persistence types соседнего модуля.

## 7. Проблемные места текущей реализации

### P1. StartCourse содержит несколько бизнес-владельцев

CourseEnrollmentRepository.Start одновременно отвечает за:
- правила старта Learning;
- чтение Content Catalog SQL;
- автоматическое назначение Mentorship;
- синхронизацию Conversations;
- вставку snapshot и курса.

Это наиболее критичная связность.

### P2. Mentorship напрямую пишет в таблицы Conversations и Learning

assignStudentCuratorTx обновляет conversations, participants, reads, response waits и delivery rows, а также course_enrollments. При переносе нельзя просто переместить эту функцию и оставить тот же SQL.

### P3. Conversations напрямую вызывает Mentorship implementation

CreateStudentMessage/CreateStudentMiniAppMessage вызывают assignSupportCoordinatorTx. Публичной границы Mentorship нет, а dependency direction фактически циклическая.

### P4. Learning обходит Content Catalog API

Список прямого SQL приведён в разделе 4. Особенно важно, что private content tables используются не только в StartCourse, но и при SubmitAnswer, review queue, чтении ответов и прогрессе.

### P5. Snapshot publication consistency не оформлена как один контракт

Публичный ListPublishedCourseLessons собирает данные последовательными запросами. StartCourse проверяет readiness и вставляет snapshot отдельными SELECT в READ COMMITTED. Точная версия урока фиксируется, но согласованный revision всего курса не является отдельным API value.

### P6. Identity Access не закрывает все query capabilities

Learning продолжает использовать StudentService; Mentorship и Conversations напрямую проверяют staff_accounts/roles. Нужны public contracts для:
- active student status;
- active staff status;
- role/permission checks;
- eligibility staff для назначения curator.

Для проверки статуса, который должен оставаться актуальным вплоть до commit, capability должна работать в общей UoW, а не только вернуть результат независимого предварительного SELECT.

### P7. RLS-профили имеют разную модель доступа

Нельзя выполнять student transaction на bible_system только ради глобального чтения нагрузки. Это отключит защиту FORCE RLS и расширит доступ.

### P8. Два notification queue не являются универсальным event bus

Delivery queues заточены под transport и повторную отправку, а не под интеграционные события для всех модулей. ConversationEventHub — volatile signal, не outbox.

### P9. Delivery не exactly-once

Lease + retry гарантируют повторяемость обработки, но внешний Telegram send и запись sent не разделены общей транзакцией. Повтор после crash может создать дубликат.

### P10. Semantics student_lesson_completed неоднозначна

staff_event_notification_deliveries создаётся в EnrollmentRepository.Complete при отправке урока учеником. В curator mode review может быть pending, а одобрение куратора происходит позже. Имя события звучит как финальное завершение, но фактическое состояние ближе к LessonSubmitted/ReadyForReview.

### P11. Аудит разделён между двумя таблицами

audit_events используется несколькими legacy business/identity операциями; staff_audit_events — отдельная таблица Identity & Access. Их нельзя свести к одному владельцу без определения разных назначений, retention и прав чтения. Запись аудита, являющаяся обязательным следствием команды, должна попадать в ту же UoW.

### P12. ApproveLesson частично атомарен

Каждый ReviewAttempt атомарен, но массовое одобрение урока выполняет серию транзакций. Частичный прогресс допустим текущим контрактом, но должен быть документирован.

### P13. Ручное и автоматическое распределение не используют единый global lock

Это может нарушить точность глобального least-loaded выбора под конкурентной нагрузкой, хотя unique active assignment index сохраняет максимум одно назначение на ученика.

### P14. Identity и student business metadata пока смешаны в одной таблице

students содержит account/profile/Telegram identity, legacy compatibility mirror course_mode_policy и staff_label. Владение course_mode_policy уже закреплено за Referrals; поле в students будет удалено после перевода legacy Learning persistence. Владение staff_label ещё требует решения Mentorship/Staff CRM.

## 8. Сравнение трёх моделей взаимодействия

| Критерий | 1. Отдельные синхронные публичные API | 2. Общий Transaction Runner / UoW | 3. Устойчивые события и outbox |
|---|---|---|---|
| Атомарность | Только внутри каждого вызванного модуля; между committed calls её нет | Полная атомарность действий в одной PostgreSQL transaction | Атомарны producer state + outbox insert; consumer effect отдельно |
| Откат | Ошибка следующего модуля не откатывает уже committed предыдущий вызов | Rollback отменяет изменения всех участников UoW | После commit producer state не откатывается; исправление через retry/compensation |
| Повторные попытки | Каждый API должен иметь свою идемпотентность; повтор orchestration может оставить частичные результаты | Повторяется вся команда; нужны command idempotency и защита от side effects | Consumer обязан безопасно повторять event; lease возвращает просроченную задачу |
| Идемпотентность | Необходима на каждой публичной write-команде | Необходима на command boundary; constraints сохраняют uniqueness | event_id/inbox dedup + уникальные business keys обязательны |
| Отказоустойчивость | Синхронная зависимость от доступности каждого API; partial success вероятен | Все участники одной БД должны быть доступны; если один шаг падает, весь command откатывается | Producer не ждёт consumer; очередь переживает restart; consumer failure задерживает проекцию/доставку |
| Сложность | Низкая/средняя для read API, высокая для компенсаций write workflow | Высокая: transaction propagation, ownership contracts, locks, role scope и тестирование | Средняя/высокая: outbox schema, schema evolution, inbox, retry, lease, DLQ и порядок событий |
| Риск потери бизнес-данных | Высокий риск частично зафиксированного workflow при write calls | Низкий для изменений в одной PostgreSQL transaction | Низкий при atomic outbox; без outbox commit-before-publish создаёт окно потери |
| RLS и runtime/system | Каждый модуль выбирает свой pool; отдельные транзакции не разделяют RLS context и row locks | Один transaction context задаёт один role/RLS scope; runtime нельзя незаметно эскалировать в system | Producer пишет outbox в своём RLS scope; worker использует system; потребитель должен проверять авторизацию по актуальным контрактам |
| Согласованность | Синхронный ответ может быть свежим, но несколько отдельных commit не образуют единое состояние | Strong consistency в общей БД на commit | Eventual consistency; порядок и дубликаты должны быть частью контракта |
| Подходящие сценарии | Content reads, DTO, identity lookup, проверки без общего write invariant | Course start, curator assignment/transfer, review decision с feedback message | Telegram delivery, reminders, notifications, analytics, secondary read models |

### 8.1. Вариант 1: отдельный синхронный API

Полезен для публичных query contracts и операций, которые не обязаны откатываться вместе.

Неподходящий пример: Learning вызывает Mentorship.Assign, тот коммитит назначение; затем Learning вставляет course_enrollment_lessons и получает ошибку. В результате ученик назначен куратору, но course run отсутствует. Обратная последовательность также может оставить course run без назначения.

Compensating action не равно rollback: компенсация сама может упасть, конкурировать с новым действием и должна учитывать уже произошедшие эффекты.

### 8.2. Вариант 2: общий Transaction Runner / Unit of Work

Это предпочтительная модель для коротких write workflows, где текущий код уже требует all-or-nothing и данные расположены в одной PostgreSQL database.

Критическое условие: у операции должен быть один владелец use case и один transaction boundary. Модуль не должен независимо открывать/коммитить вложенную транзакцию, когда вызывается как участник UoW.

Не следует передавать публичным API сырой pgx.Tx. Рекомендуется закрытая инфраструктурная capability/transaction context, доступная в Composition Root. Module application ports получают контекст UoW, а их persistence adapters используют уже открытую транзакцию. Сам Transaction Runner владеет Begin/Commit/Rollback, выбором pool и установкой RLS identity.

Один UoW работает либо как runtime student scope, либо как trusted system scope. Не должно быть переключения runtime transaction в system посреди выполнения. Для глобального least-loaded чтения может использоваться отдельный bible_system read pool, как сейчас, но все записи остаются в исходной транзакции, а выбранный curator повторно проверяется и блокируется в исходной роли.

### 8.3. Вариант 3: outbox и устойчивые события

Подход подходит для Notifications и Analytics, потому что Telegram send, аналитические агрегаты и вторичные проекции не должны удерживать блокировки основного бизнес-сценария.

Producer записывает domain state и event/outbox record в одном UoW. Worker получает событие по lease/claim, выполняет обработку, записывает inbox/dedup marker и результат. Внешний эффект повторяется безопасно настолько, насколько это позволяет API.

Событие должно иметь event_id, event_type, schema_version, aggregate_type/id/version, occurred_at и минимальный payload. Не следует помещать в event секреты, полные ответы, приватный текст или лишние персональные данные.

Outbox не решает мгновенную согласованность прав доступа. Если transfer должен немедленно лишить прежнего куратора доступа к ученику, проверка доступа идёт через текущий Mentorship state, а не ожидает доставки события в Analytics/Notifications.

## 9. Рекомендуемая архитектура

### 9.1. Основное правило

**Команда принадлежит одному модулю по бизнес-смыслу; транзакция принадлежит application use case, который исполняет команду.** Внутри одной PostgreSQL transaction несколько модулей могут выполнить свои операции, но каждый модуль изменяет только свои таблицы через собственный application port/adapter.

Transaction Runner — инфраструктурная способность Composition Root, не новый бизнес-модуль и не владелец таблиц.

### 9.2. StartCourse

Владелец команды: Learning.

1. Learning вызывает Content Catalog public API GetPublishedCourseSnapshot. API должен возвращать цельный упорядоченный snapshot с exact lesson_version_ids из одного согласованного read snapshot.
2. Learning валидирует snapshot через CourseRun domain.
3. Transaction Runner открывает runtime transaction с student RLS identity.
4. Identity Access проверяет active student в том же transaction scope; student row блокируется/валидируется до начала записи.
5. Learning блокирует/проверяет текущий course run и active run invariant.
6. Для curator mode Learning вызывает Mentorship.EnsureCourseCoordinator в той же UoW. Mentorship сериализует automatic allocation, выбирает least-loaded candidate через доверенный system read, затем проверяет/блокирует выбранного staff и записывает только student_curator_assignments.
7. Mentorship вызывает Conversations.ApplyAssignment в той же UoW для создания/обновления диалога и participant state. Conversations изменяет только свои таблицы.
8. Learning создаёт course_enrollments и course_enrollment_lessons из ранее полученного immutable content snapshot. Сохраняет только полученные version IDs, никогда не выбирает latest version повторно.
9. Producer записывает обязательные outbox events в том же transaction, если для команды нужны внешние уведомления.
10. Transaction Runner делает один COMMIT.

Если шаг 6–8 падает, назначение, conversation projection, course run и snapshot откатываются вместе.

Если curator отсутствует, сохранить текущую семантику: ErrNoCurator и отсутствие нового course run. Изменение на awaiting_curator до назначения возможно только как отдельное продуктово-архитектурное решение.

### 9.3. Transfer/EndCuratorAssignment

Владелец команды: Mentorship.

1. Transaction Runner открывает system transaction.
2. Identity Access проверяет active administrator и полномочия; проверка должна оставаться валидной до commit, а не только быть предварительным SELECT до блокировки ученика.
3. Mentorship блокирует student и assignment state, записывает историю transfer/end и применяет политику нагрузки.
4. Mentorship вызывает Learning port для изменения ссылки/статуса активного curator-mode course run.
5. Mentorship вызывает Conversations port для синхронизации assigned curator, participants и read state.
6. Изменения delivery/notification не должны приводить к прямому SQL Mentorship в таблицы Notifications. Создаётся notification intent/event в той же UoW или вызывается transaction-aware Notifications port.
7. В одной транзакции фиксируются assignment, Learning projection, Conversations state, business audit и durable outbox intent.

Для строгого least-loaded распределения ручной assignment и automatic allocation должны использовать одну согласованную concurrency policy — например общий advisory lock для assignment changes либо другой механизм сериализации/учёта нагрузки. Уникальный индекс на одного активного назначенного куратора оставляется как последняя DB-защита.

### 9.4. Conversations

Владелец: Conversations.

- Создание диалога и participants — Conversations.
- Отправка/редактирование/пагинация сообщений и read markers — Conversations.
- Статусы диалога и response-wait business state — Conversations.
- Проверка текущего assignee делегируется Mentorship API.
- Создание student message может синхронно попросить Mentorship обеспечить support curator внутри общей runtime UoW, если эта бизнес-семантика сохраняется.
- Запись notification intent выполняется в той же UoW, но Telegram send — только worker-ом Notifications.

Conversations не обновляет student_curator_assignments и не выбирает least-loaded curator самостоятельно.

### 9.5. Learning review и completion

Владелец ReviewAttempt и состояния lesson/course completion: Learning.

- Learning открывает system-scoped UoW для staff review.
- Identity Access даёт verified staff identity, Mentorship подтверждает актуальное назначение/право проверять ученика.
- Learning блокирует attempt/lesson/course, записывает review и обновляет свой learning state.
- При needs_revision Learning вызывает Conversations.CreateFeedbackMessage внутри той же UoW; Conversations сохраняет message и notification intent в своей таблице/контракте.
- Все обязательные audit записи и outbox intents фиксируются вместе с review.
- ApproveLesson сохраняет нынешнюю семантику частичной атомарности (отдельный ReviewAttempt на попытку), пока отдельное решение не потребует all-or-nothing для всего урока.

### 9.6. Notifications

Владелец: Notifications.

- Notifications владеет staff_notification_preferences, durable delivery records, lease/claim, retry, terminal failure, quiet hours и transport workers.
- Conversations передаёт событие о созданном сообщении/response wait.
- Learning передаёт событие об отправке/завершении урока с однозначным event name.
- Mentorship передаёт assignment/transfer events для переназначения или отмены уведомлений.
- Notifications не должен самостоятельно читать приватные assignment/message tables для бизнес-решений. При необходимости проверить текущего получателя он вызывает публичные authorization/query capabilities Identity и Mentorship либо получает versioned recipient snapshot и проверяет его версию.
- Внешняя отправка выполняется только после commit.
- Lease обеспечивает восстановление после crash; event_id/delivery unique key и inbox обеспечивают идемпотентность обработки, но не обещают exactly-once Telegram delivery.

Текущие conversation_message_deliveries и staff_event_notification_deliveries можно мигрировать постепенно. До окончания миграции worker может работать с существующими таблицами, но новые producer-ы не должны добавлять прямой cross-module SQL.

### 9.7. Identity & Access

Владелец student/staff identity, account status, Telegram bindings/sessions, staff roles, passwords, MFA и auth audit — Identity & Access.

Learning знает StudentID и verified session identity, но не хранит пароль, MFA, Telegram session token или роли. Mentorship знает StaffID/StudentID и спрашивает Identity & Access о текущем статусе и eligibility. Conversations использует verified actor и public authorization checks, не читает staff_roles напрямую.

Текущая смесь fields в students следует разбирать отдельно: account/profile поля принадлежат Identity; staff_label требует отдельного решения о Mentorship/Staff CRM. Владение course_mode_policy закреплено за Referrals: отдельная sparse override table содержит curator_only, отсутствие строки означает choice. Learning читает это только через Referrals public API. Legacy students.course_mode_policy пока остаётся compatibility mirror.

### 9.8. Analytics

Analytics не участвует в обязательной записи Learning, Mentorship или Conversations. Он получает только versioned outbox events, строит собственные проекции и может отставать. Потеря/повтор consumer delivery не должны изменять бизнес-состояние.

## 10. План безопасной миграции

Миграция должна сохранять текущие integration tests и идти небольшими вертикальными срезами. Не совмещать перенос пакетов с изменением бизнес-семантики.

### Этап 0. Закрепить поведение

- Сохранить integration tests на atomic course snapshot, concurrent starts, no-curator rollback, curator transfers, review idempotency, conversation delivery rollback, lease recovery и RLS.
- Добавить/сохранить regression tests на race между публикацией версии и созданием course snapshot.
- Зафиксировать event semantics: lesson submitted vs approved/completed.

### Этап 1. Довести Learning Domain до application boundary

Реализовано в main:
- Domain CourseRun lifecycle и CourseModePolicy;
- Application StartCourseRunService и OpenCourseRunLessonService;
- Ports для student-scoped Unit of Work, Identity checks, Content snapshot, Mentorship coordinator и Learning persistence;
- unit tests для транзакционных границ, rollback и sequential lesson access.

Реализовано в рабочих ветках:
- стабильный public Learning API для старта Course Run и получения openable lesson;
- адаптер Content Catalog snapshot к Learning PublishedCourseSnapshotReader;
- StudentUnitOfWork с ambient transaction context, runtime pool и transaction-local RLS;
- CourseRunStore для CourseRun persistence и immutable lesson snapshot, со standalone RLS reads и запретом write без ambient UoW;
- PostgreSQL integration tests на ownership/RLS/rollback/run lifecycle.
- transaction-aware Referrals CourseModePolicyReader и Learning adapter; Referrals policy table хранит только curator_only override, отсутствие записи означает choice;
- Production Composition Root wiring для Learning Application/Public API в общий HTTP Mini App и Telegram dependency graph; legacy response/progress and curator paths остаются временно подключёнными;
- fail-closed guard против старого незавершённого lesson progress без course_run, с тестами Application rollback и PostgreSQL/RLS integration.

Реализовано в этой рабочей ветке:
- публичный Identity StudentAccessService для advisory-проверки статуса и повторной проверки в общей транзакции;
- Identity PostgreSQL adapter повторно проверяет account_status под SELECT FOR UPDATE, используя ambient transaction и RLS student scope;
- Learning adapter зависит только от Identity public api и переводит ошибки в собственную Domain vocabulary.

Остаётся:
- публичный Referrals CourseModePolicyReader и Learning adapter для чтения referral policy в ambient student UoW;
- Mentorship CourseCoordinatorAssigner, который должен участвовать в том же transaction context;
- Composition Root wiring и inbound HTTP/Telegram adapters;
- удалять legacy Learning SQL только после подтверждения эквивалентного поведения.

### Этап 2. Закрыть Content Catalog boundary

Реализовано в рабочей ветке:
- GetPublishedCourseRunSnapshot public API;
- PostgreSQL adapter и integration test для единого snapshot read;
- consumer-side Learning adapter, который обращается только к публичному Content Catalog API.

Остаётся:
- решить, требуется ли отдельный course revision token;
- перенести progress, lesson enrollment, answer validation, curator answers и review queue reads на публичные Content Catalog contracts;
- сохранить exact archived lesson-version reads и убрать прямые Learning SQL к catalog-owned таблицам.

### Этап 3. Ввести Transaction Runner и Learning StartCourse orchestration

В main определён Application-контракт StudentUnitOfWork. В текущей рабочей ветке добавлена и подключена production student-scoped реализация: runtime pool открывает ровно одну transaction, GUC app.rls_student_id/app.rls_telegram_id устанавливаются transaction-locally до запросов, context передаёт ограниченный Executor без Begin/Commit/Rollback, вложенный UoW отклоняется.

CourseRunStore:
- write methods требуют ambient student transaction и отвергают mismatch student scope;
- reads вне UoW открывают короткую RLS-scoped transaction; reads внутри UoW используют уже открытую транзакцию;
- course_enrollments и frozen course_enrollment_lessons создаются одной атомарной операцией;
- Run state восстанавливается по typed IDs/mode/status и проверенному Domain snapshot.

Реализовано в этой рабочей ветке:
- transaction-aware Identity ActiveStudentReader/StudentAccessChecker с повторной проверкой статуса и блокировкой student row в ambient UoW.

Остаётся:
- Mentorship coordinator operations внутри того же UoW и удаление временного fail-closed coordinator boundary;
- Mentorship operations внутри того же UoW;
- system-scoped UoW только для тех use cases, которым он действительно нужен;
- реальный multi-module rollback после подключения всех peer adapters.

### Этап 4. Выделить Mentorship

- Перенести student_curator_assignments, assignment history, least-loaded policy, assignment/transfer/end и eligibility queries.
- Определить transaction-aware port для Learning и Conversations.
- Перевести ручную и автоматическую выдачу на общий concurrency policy.
- Оставить Identity владельцем staff accounts/roles и предоставить Mentorship публичный eligibility contract.
- Сохранить текущие access rules: curator видит только актуально закреплённых учеников; transfer немедленно прекращает прежний доступ.

### Этап 5. Выделить Conversations

- Перенести conversations, participants, messages, reads и response waits.
- Перенести все прямые обращения Mentorship к таблицам Conversations в module ports.
- Перенести auto support coordinator на Mentorship API в общей UoW.
- Сохранить idempotency по Telegram chat/message ID и Mini App client_message_id.
- Сохранить атомарную запись message + durable notification intent.

### Этап 6. Выделить Notifications

- Перенести delivery repositories, staff preferences и workers.
- Определить единый event/delivery contract; старые две очереди мигрировать без одномоментного rewrite.
- Добавить inbox/idempotency для domain event consumers и retry/lease metrics.
- Заменить прямые SQL проверки Mentorship/Conversations на public current-recipient/authorization contract.
- Явно решить, что является business event, а что delivery task.

### Этап 7. Завершить Identity Access boundary

- Перенести staff Telegram linking и убрать legacy StaffTelegramRepository dependency.
- Заменить legacy StudentService на Identity public API.
- Добавить transactional identity/authorization capability для сценариев, где account status/role должен быть актуален до commit.
- Убрать прямые staff_accounts/staff_roles/staff_role_assignments reads из Mentorship/Conversations/Learning.
- Отдельно решить ownership полей students.

### Этап 8. Подключить Analytics

- Определить стабильный versioned event schema и event retention.
- Сначала отправлять только минимальные агрегируемые события без секретов и избыточных персональных данных.
- Создать идемпотентных consumers и rebuildable read models.
- Не допускать write dependency из бизнес-модулей в Analytics.

### Этап 9. Удалить legacy paths

- Найти оставшиеся direct imports/SQL cross-boundary.
- Проверить RLS и DML grants после каждого migration slice.
- Удалять старые repositories/constructors только когда все consumers переведены.
- Сохранять regression coverage на каждую удаляемую legacy capability.

## 11. Нерешённые вопросы и ограничения

1. **Нет куратора при curator-mode старте:** сохраняем текущий отказ без course run или меняем продуктовую семантику на awaiting_curator? В этом документе рекомендовано сохранить текущий отказ.
2. **Значение lesson completed:** уведомление сейчас отправляется при отправке урока, до ручного approval. Нужно выбрать термины LessonSubmitted, LessonReadyForReview и LessonApproved/Completed.
3. **Владелец course_mode_policy:** решено - Referrals владеет referral-derived policy и sparse table `student_course_mode_policies`; Learning владеет правилом применения политики к будущему Course Run. `students.course_mode_policy` временно сохраняется как legacy compatibility mirror и синхронно обновляется старым referral write path.
4. **Владелец staff_label:** сейчас это внутреннее staff-facing поле student. Предварительно Mentorship/Staff CRM, но нужен продуктовый owner.
5. **Владелец lesson_mode_enabled:** оно хранится рядом с chat mode и влияет на routing ответов куратора, но название связано с обучением. Предварительно Conversations владеет interaction mode; Learning получает только read/policy signal.
6. **Куратор в course_enrollments:** нужно решить, будет ли это внешний reference/projection или отдельная immutable assignment reference. Нельзя допустить второй source of truth.
7. **Аудит:** нужно разделить generic business audit_events и Identity staff_audit_events и определить retention/read permissions. Не объединять их механически.
8. **Outbox schema:** проекту нужен versioned generic integration outbox/inbox только если межмодульные consumers требуют replay/rebuild. Текущие delivery queues сами по себе такой шиной не являются.
9. **Ordering и duplicate policy:** определить aggregate version, event ordering, dedup retention, poison event handling и dead-letter/replay.
10. **Доступ к актуальному назначению:** Mentorship API должен иметь query/transaction-aware контракт, который не допускает stale authorization между проверкой и commit.
11. **Глобальная нагрузка:** единый lock на все manual/automatic assignment прост, но может стать bottleneck. Можно заменить на более точную конкурентную модель, если будет измерена реальная нагрузка.
12. **Transaction API shape:** сырой pgx.Tx не должен стать публичной зависимостью бизнес-модулей. Нужно выбрать закрытый transaction context/UnitOfWork interface и определить запрет nested transaction.
13. **Content snapshot consistency:** Content Catalog должен гарантировать единый published snapshot. Exact archived version читается, но нужно определить, допускается ли course curriculum removal сразу после snapshot read и как версионируется сам curriculum.
14. **Текущие тесты не запускались в рамках этого аналитического аудита:** исследованы test sources и assertions. Это не отчёт о прохождении CI или integration test suite.

## 12. Проверенные ключевые файлы и миграции

### Learning и Content Catalog
- backend/internal/repository/course_enrollment.go
- backend/internal/repository/course_enrollment_progress.go
- backend/internal/repository/enrollment.go
- backend/internal/repository/submission.go
- backend/internal/repository/progress.go
- backend/internal/repository/answer.go
- backend/internal/repository/curator_answers.go
- backend/internal/repository/curator_review_queue.go
- backend/internal/repository/curator_reviews.go
- backend/internal/service/learning.go
- backend/internal/service/learning_courses.go
- backend/internal/service/learning_answers.go
- backend/internal/service/learning_navigation.go
- backend/internal/service/learning_content_reader.go
- backend/internal/modules/learning/domain/*
- backend/internal/modules/learning/application/course_runs.go
- backend/internal/modules/learning/application/course_runs_test.go
- backend/internal/modules/learning/ports/course_runs.go
- backend/internal/modules/learning/api/*
- backend/internal/modules/learning/adapters/contentcatalog/*
- backend/internal/modules/learning/adapters/postgres/*
- backend/internal/platform/postgres/transaction_context.go
- backend/internal/repository/learning_postgres_adapter_integration_test.go
- backend/internal/modules/contentcatalog/api/course_run_snapshot.go
- backend/internal/modules/contentcatalog/api/learning_content.go
- backend/internal/modules/contentcatalog/api/*
- backend/internal/modules/contentcatalog/application/learning_content.go
- backend/internal/modules/contentcatalog/adapters/postgres/learning_content.go
- backend/cmd/api/learning_content_adapter.go
- backend/cmd/api/application_services.go

### Mentorship и Conversations
- backend/internal/repository/staff_assignments.go
- backend/internal/repository/staff_students.go
- backend/internal/repository/conversations.go
- backend/internal/repository/conversation_messages.go
- backend/internal/repository/conversation_modes.go
- backend/internal/repository/conversation_reads.go
- backend/internal/service/staff_management.go
- backend/internal/service/conversations.go
- backend/internal/service/conversation_messages.go
- backend/internal/service/conversation_events.go

### Notifications и Identity Access
- backend/internal/repository/conversation_delivery_claim.go
- backend/internal/repository/conversation_delivery_retry.go
- backend/internal/repository/conversation_delivery_success.go
- backend/internal/repository/staff_event_notifications.go
- backend/internal/repository/staff_notifications_preferences.go
- backend/internal/telegrambot/delivery_worker.go
- backend/internal/telegrambot/staff_notification_worker.go
- backend/internal/modules/identityaccess/api/*
- backend/internal/modules/identityaccess/application/*
- backend/internal/modules/identityaccess/adapters/postgres/*
- backend/cmd/api/identity_access.go

### Ключевые migrations
- 000001_initial_schema
- 000007_conversation_access
- 000009_curator_notifications
- 000010_response_reminders
- 000012_course_enrollments
- 000017_miniapp_conversation_idempotency
- 000025_student_data_rls
- 000026_runtime_dml_least_privilege
- 000030_staff_audit_events
- 000031_student_personal_data_privacy
- 000032_staff_referral_course_mode_policy
- 000035_answer_attempt_enrollment_consistency
- 000036_separate_runtime_system_rls_roles
- 000037_course_enrollment_lesson_course_integrity
- 000038_course_publication_timestamp_consistency
- 000039_conversation_delivery_sent_recipient_integrity
- 000041_query_index_alignment
- 000042_staff_event_notification_deliveries
- 000043_staff_unread_notification_reminders
- 000044_staff_lesson_referral_codes
- 000045_course_categories

---

## Итог

Для Bible_Lesson подходит не один универсальный стиль взаимодействия, а контролируемая комбинация:

- public APIs для модульного чтения и identity/content contracts;
- один явный Unit of Work для синхронных бизнес-инвариантов, которые сейчас требуют совместного rollback;
- durable outbox/events для внешних уведомлений и Analytics.

Самый важный принцип миграции: **сначала определить владельца команды и источника истины, затем передать SQL и транзакцию, и только после этого переносить пакет**. Простое перемещение legacy repository в новый модуль не создаст настоящую модульную границу.
