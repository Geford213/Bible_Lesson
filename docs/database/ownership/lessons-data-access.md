# Lessons Service: аудит владения данными и доступа к PostgreSQL

> Статический архитектурный аудит исходного кода на commit **dcfe8ea99aa36eaaa46e97fda21734268d293ce1** ветки **integration/postgresql-foundation**.
>
> В рамках аудита изменяется только этот документ. SQL, миграции, таблицы, grants, RLS, repository adapters, бизнес-логика, API и Compose не изменялись.

## Метод и границы достоверности

Изучены composition root, configuration/database adapters, все 27 исходных Go-файлов в **lessons/internal/repo** (включая SQL-строки и динамические SQL-фрагменты), доменные сервисы, HTTP handlers и internal ACL, клиенты Auth/User/Notifications, документация и Compose/bootstrap PostgreSQL, а также соседние интеграции User Service, Lessons Bot и importDOCX. SQL-инвентаризация построена по обращениям из repository adapters; таблицы из соседнего User Service не включены в Lessons inventory.

**Важно о схеме БД.** В репозитории нет физического DDL Lessons: **db/migrations/** содержит только **.gitkeep**, а в **lessons/** нет SQL schema/migration files. Все найденные SQL-обращения используют неуточнённые имена таблиц. Поэтому запись **public.table_name** ниже — ожидаемое разрешение имени при стандартном PostgreSQL search_path, а не подтверждение live-каталога. Схема, существование таблиц, реальные constraints, индексы, RLS policies и grants не могли быть подтверждены запросом к запущенной БД. Это необходимо проверить отдельно перед проектированием миграций.

Метки:
- **Факт** — непосредственно следует из исходного кода или конфигурации.
- **Вывод** — архитектурное следствие наблюдаемого поведения.
- **Рекомендация** — требование к будущему проектированию, не выполненное в рамках аудита.

## 1. Lessons Service data responsibility

### 1.1. Что принадлежит Lessons

**Факт.** Lessons содержит собственный контекст каталога и обучения: категории и курсы, включение уроков в курсы, уроки и их версии, вопросы и учебные материалы, запуск курса и прохождение уроков, текущие ответы и историю отправок, результаты автоматической обработки и проверку куратором, кеш библейских глав и очередь подготовки Telegraph-ссылок. Соответствующие SQL-операции локализованы в **lessons/internal/repo**.

**Вывод.** Основная граница владения должна проходить по смыслу данных, а не по наличию идентификатора студента в строке:
- Student identity, account status, Telegram identity, профиль, текущие назначения кураторов, роли персонала и referral ownership — User Service.
- Course catalog, enrollment, pinned learning plan, progress, submitted answers, attempts and reviews — Lessons.
- Staff authentication/session and session freshness — Auth Service.
- Conversations, curator feedback messages, Telegram update receipts and durable student-message delivery — User Service / conversation-delivery owner.
- Общий audit ledger — platform-level shared concern; единоличный владелец здесь не назначается данным аудитом.

Lessons должен хранить внешний student ID как ссылку-идентификатор в своих учебных записях, но не копировать сущность студента или источник истины о текущем кураторе. Поле curator staff ID в запуске курса является локальным историческим/операционным snapshot, а не переносом владения назначением.

### 1.2. Composition root и фактические пулы

В **lessons/cmd/main.go** открываются два пула: runtime с ожидаемой ролью **lessons_runtime** и **BYPASSRLS=false**, system с ролью **lessons_system** и **BYPASSRLS=true**. Там же собираются все repository adapters и сервисы: [main.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/cmd/main.go#L26-L78).

| Adapter | Фактически переданный пул | Зона использования |
|---|---|---|
| CatalogRepository | system | public catalog reads и staff authoring |
| ContentRepository | runtime | lesson/question content reads |
| EnrollmentRepository | scoped wrapper(runtime + system) | student lesson enrollment/progress |
| CourseEnrollmentRepository | scoped wrapper(runtime + system) | course run and pinned lessons |
| AnswerRepository | scoped wrapper(runtime + system) | student submission + system-side evaluation status |
| CuratorLearningRepository | system | curator review queue, answers and review |
| BibleChapterRepository | runtime | Bible chapter cache and Telegraph jobs |
| DashboardStatisticsRepository | system | staff dashboard aggregates and privacy export/delete |

**Критический вывод:** один и тот же CatalogRepository, созданный на systemPool, используется и публичным каталогом для Mini App / Lessons Bot, и staff authoring. Публичный GET read path, таким образом, исполняется ролью **BYPASSRLS**, хотя он не является staff-authorized операцией. Обнаруженный запрос читает опубликованный учебный каталог, а не доказывает утечку ответов студентов; проблема — нарушение least privilege и незащищённая от будущего расширения граница привилегированного пула. См. [catalog.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/catalog.go#L12-L290) и composition root.

## 2. Полный список таблиц

В исходных Lessons repository adapters найдено 23 различных table references. Дополнительных таблиц в проверенных non-test SQL-операциях Lessons не обнаружено.

| № | Ожидаемое имя | Назначение и связи, ожидаемые по SQL | Владение / транзакционная область |
|---:|---|---|---|
| 1 | **public.course_categories** | Справочник категорий; родитель для courses по category_id; сортировка и default-category lookup. | Lessons; category authoring transaction / catalog read. |
| 2 | **public.courses** | Course catalog; category_id, slug, publication status/timestamps; parent для course_lessons и course_enrollments. | Lessons; draft/publish transactions, snapshots читает enrollment. |
| 3 | **public.course_lessons** | Связь course ↔ lesson с position; используется каталогом и при создании course-run snapshot. | Lessons; запись при authoring, чтение при публикации/старте курса; обычное удаление не найдено. |
| 4 | **public.lessons** | Стабильная идентичность урока; parent для lesson_versions и relation для course_lessons. | Lessons; draft create/revision/publication locks and metadata operations. |
| 5 | **public.lesson_versions** | Версионированное содержимое урока, version_number/status/title/description; parent для вопросов и snapshot reference. | Lessons; draft edit, publish/archive transactions; pinned by course_enrollment_lessons and lesson_enrollments. |
| 6 | **public.lesson_questions** | Вопросы конкретной lesson_version; question_number, prompt, expected answer/type. | Lessons; draft-only authoring and version-copy transaction; read in learning/review. |
| 7 | **public.question_options** | Answer choices for a question, including correctness and order. | Lessons; question authoring/edit transaction; copied per version; read for presentation/evaluation. |
| 8 | **public.question_criteria** | Rubric/evaluation criteria per question. | Lessons; question authoring/edit transaction; copied per version. |
| 9 | **public.question_common_mistakes** | Typical mistakes and explanations per question. | Lessons; question authoring/edit transaction; copied per version. |
| 10 | **public.bible_passages** | Text/reference/source metadata for biblical excerpts; can be linked to questions. | Lessons curricular content; question authoring transaction. The canonical Bible source/content rights remain external/open. |
| 11 | **public.question_bible_passages** | Ordered many-to-many link between question and Bible passage. | Lessons; question authoring/edit/revision transaction. |
| 12 | **public.course_enrollments** | Student course run: student_id, course_id, run_number, mode, curator_staff_id snapshot, status and timestamps. | Lessons; User supplies current identity/policy/curator context, but run itself is Lessons-owned. |
| 13 | **public.course_enrollment_lessons** | Snapshot of lesson_id, lesson_version_id and position included in a given course run. | Lessons; inserted atomically with course run; immutable-by-convention run snapshot. |
| 14 | **public.lesson_enrollments** | Student’s run through a particular lesson version, status/current question/progress timestamps. | Lessons; student-scoped start/progress/complete transactions. |
| 15 | **public.student_answers** | Mutable current answer per enrollment/question; text and updated_at. | Lessons; answer-submission transaction, read for current answer/progress. |
| 16 | **public.student_answer_options** | Current selected options for a saved answer. | Lessons; replace-in-submit transaction; deletion during privacy cleanup. |
| 17 | **public.answer_attempts** | Submission history/snapshot plus processing status/evaluation metadata, idempotency key and timing. | Lessons; submit transaction; system-side processing updates; read by student/reviewer. |
| 18 | **public.answer_attempt_options** | Selected option snapshot for a specific attempt. | Lessons; same submit transaction as answer_attempts; read/export; privacy delete. |
| 19 | **public.answer_attempt_reviews** | Curator decision/feedback/reviewer staff ID and reviewed_at, keyed to an attempt. | Lessons educational review record; User Service owns authorization/identity, not this decision row. |
| 20 | **public.bible_chapters** | Cached chapter text keyed by translation/book/chapter/source metadata. | Lessons cache; runtime-pool upsert/read. |
| 21 | **public.bible_chapter_telegraph_links** | Prepared Telegraph page URL and source/content metadata for a chapter. | Lessons; link registry read/write via Bible chapter repository. |
| 22 | **public.bible_chapter_telegraph_jobs** | Durable queue status, retry time, lease and error for chapter publishing/preparation. | Lessons; enqueue/claim/complete/retry operations. Consumer is not registered in Lessons composition root examined. |
| 23 | **public.audit_events** | Shared audit ledger: actor/action/entity/details; inserted by Lessons authoring, publication and review paths. | **Shared/platform-level ownership unresolved.** Lessons is an observed writer, not a proven schema owner. |

**Ссылки на реализацию:** catalog/authoring — [catalog.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/catalog.go), [course_authoring.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/course_authoring.go); lesson/version/question content — [lesson_authoring.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/lesson_authoring.go), [lesson_publication.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/lesson_publication.go), [lesson_questions.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/lesson_questions.go), [content.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/content.go); learning/answers — [course_enrollment.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/course_enrollment.go), [enrollment.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/enrollment.go), [submission.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/submission.go), [answer.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/answer.go), [curator_reviews.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/curator_reviews.go); Bible/audit — [bible_chapters.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/bible_chapters.go), [student_privacy.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/student_privacy.go).

## 3. CRUD matrix

CRUD обозначает операции, найденные в исходном коде repository adapters. Отсутствие операции означает, что она не обнаружена в этих адаптерах, а не доказательство отсутствия административного SQL вне данного репозитория.

| Таблица | C | R | U | D | Конкретные функции / adapter |
|---|:---:|:---:|:---:|:---:|---|
| course_categories | ✓ | ✓ | — | — | CreateCourseCategory, ListCourseCategoriesForStaff, ListPublishedCourseCategories — course_authoring.go, catalog.go |
| courses | ✓ | ✓ | ✓ | — | CreateDraftCourse, catalog getters/lists, PublishCourse — course_authoring.go, catalog.go, lesson_publication.go |
| course_lessons | ✓ | ✓ | — | — | CreateDraftLesson; catalog/publication/snapshot/curator reads — lesson_authoring.go, catalog.go, course_enrollment.go |
| lessons | ✓ | ✓ | — | — | CreateDraftLesson, CreateDraftRevision and publication/revision locks — lesson_authoring.go, lesson_publication.go |
| lesson_versions | ✓ | ✓ | ✓ | — | CreateDraftLesson, UpdateDraftLessonVersion, CreateDraftRevision, PublishLessonVersion, PublishCourse |
| lesson_questions | ✓ | ✓ | ✓ | — | CreateQuestionWithMaterials, UpdateQuestionWithMaterials, CreateDraftRevision, content reads |
| question_options | ✓ | ✓ | — | ✓ | question create/update replaces collection; revision copy; reads |
| question_criteria | ✓ | ✓ | — | ✓ | question create/update replaces collection; revision copy; reads |
| question_common_mistakes | ✓ | ✓ | — | ✓ | question create/update replaces collection; revision copy; reads |
| bible_passages | ✓ | ✓ | — | ✓* | question create; question edit removes obsolete passage rows after unlinking; revision/read |
| question_bible_passages | ✓ | ✓ | — | ✓ | question create/update and revision-copy operations |
| course_enrollments | ✓ | ✓ | ✓ | ✓* | Start, progress/resume, completion/review status updates; privacy cleanup |
| course_enrollment_lessons | ✓ | ✓ | — | ✓* | Start inserts pinned lesson snapshot; progress/review reads; privacy cleanup |
| lesson_enrollments | ✓ | ✓ | ✓ | ✓* | Start, Complete, navigation/progress, answer submission; privacy cleanup |
| student_answers | ✓ | ✓ | ✓ | ✓* | Submit upserts current answer; reads; privacy cleanup |
| student_answer_options | ✓ | ✓ | — | ✓ | Submit replaces current selection; privacy cleanup |
| answer_attempts | ✓ | ✓ | ✓ | ✓* | Submit; MarkAttemptRunning, CompleteEvaluation, FailAttempt; history/review/export; privacy cleanup |
| answer_attempt_options | ✓ | ✓ | — | ✓ | Submit snapshot insert; history/export; privacy cleanup |
| answer_attempt_reviews | ✓ | ✓ | — | ✓* | ReviewAttempt inserts once; reads; privacy cleanup |
| bible_chapters | ✓ | ✓ | ✓ | — | GetChapter, SaveChapter (upsert) |
| bible_chapter_telegraph_links | ✓ | ✓ | — | — | GetTelegraphLink, SaveTelegraphLink |
| bible_chapter_telegraph_jobs | ✓ | ✓ | ✓ | — | enqueue, ClaimTelegraphChapterJob, CompleteTelegraphChapterJob, RetryTelegraphChapterJob |
| audit_events | ✓ | — | — | — | INSERT in authoring/publication/review transaction; no Lessons read/update/delete found |

* Удаление в этих таблицах обнаружено только в сценарии privacy cleanup, а не как обычный business CRUD. Для bible_passages удаляются orphaned rows после отвязки от редактируемого вопроса. В таблицах lesson_questions и lesson_versions обычного DELETE не найдено. В матрице указаны только фактические SQL-операции; SQL DDL constraints по исходникам неизвестны.

Основные источники CRUD:
- [course_authoring.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/course_authoring.go#L12-L197), [lesson_authoring.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/lesson_authoring.go), [lesson_publication.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/lesson_publication.go#L10-L323), [lesson_questions.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/lesson_questions.go).
- [course_enrollment.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/course_enrollment.go#L36-L280), [progress.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/progress.go), [submission.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/submission.go#L1-L260), [student_privacy.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/student_privacy.go#L11-L117).
- [answer.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/answer.go#L50-L256), [curator_reviews.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/curator_reviews.go#L14-L206), [bible_chapters.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/bible_chapters.go#L33-L470).

## 4. Data ownership matrix

| Группа данных | Предполагаемый владелец | Кто читает | Кто изменяет | Что выдаётся другим сервисам | Что запрещено изменять напрямую |
|---|---|---|---|---|---|
| Course catalog | Lessons | Mini App, Lessons Bot, staff UI, User Service (validation/referral metadata) | Lessons staff authoring/publication | Published course/category/lesson metadata and stable IDs | Любому внешнему сервису не следует напрямую писать courses/course_lessons |
| Course categories | Lessons | catalog clients, staff UI | Lessons staff | Category ID/title/order | External services must not mutate category records |
| Lessons | Lessons | catalog, authoring, learning, importDOCX through constrained API | Lessons staff/import endpoint | Stable lesson ID and published metadata | Нельзя напрямую переписывать содержание опубликованной версии |
| Immutable lesson versions | Lessons | learning clients, staff, course-run snapshot | Lessons authoring/publish workflow | Version ID, display content via API | Внешние сервисы не должны UPDATE/DELETE версии или обходить draft/publish workflow |
| Questions and educational content | Lessons | student learning, staff review, Lessons Bot | Lessons authoring on draft versions | Question prompt/type/options/passages; expected/correct content only to authorized staff/reviewer flows | Внешние сервисы не должны менять options, criteria, correctness, rubrics or passage links |
| Student identity | User Service | Lessons via internal DTO/API, Auth via identity/session contracts | User Service | Stable student ID, active status, display/profile projection, Telegram mapping as needed | Lessons не владеет profile/Telegram ID/account status and must not mutate User tables |
| Curator assignment and staff roles | User Service | Lessons through current assignment/projection and authorization endpoints | User Service | Active curator ID, list of assigned students, allow/deny decisions | Lessons не должен создавать/переназначать назначения через shared DB или считать локальное curator ID источником истины |
| Student enrollment | Lessons | student, staff and internal learning clients | Lessons | Course run and lesson enrollment IDs/status | User Service не должен непосредственно менять enrollment rows |
| Student learning progress | Lessons | student cabinet, staff dashboard, User Service progress projection | Lessons progress/navigation workflow | Aggregate counts/status and authorized learning IDs | External services не меняют current question/status/progress tables directly |
| Student answers and attempts | Lessons | student owner, authorized curator/reviewer, processing subsystem | Lessons submission and evaluation subsystem | Student-specific answer state only through scoped API/authorization | User Service/Bot/other services не должны писать answer tables напрямую |
| Answer review | Lessons (decision record) | student, authorized curator, dashboard summaries | Lessons records review decision | Review state/feedback via API; conversation feedback is separately sent to User | User Service owns curator identity/authorization, but not answer_attempt_reviews |
| Bible content | Lessons owns curricular passage references and chapter cache; origin of source text is external | lessons and bot | Lessons cache pipeline / staff authoring | Passage reference, chapter data and prepared link | External Bible APIs are not owners of student learning data; do not update question associations |
| Telegram publishing/delivery | Split ownership: Bible/Telegraph preparation data in Lessons; student conversation/delivery/update receipt data in User Service | Lessons Bot and services via internal contracts | Each owning service | Prepared chapter URL; delivery status/authorization; message projection | Bot must not mutate either DB directly; User-service-owned delivery state is not a Lessons table |
| Audit records | Shared/platform owner unresolved | Platform audit tooling (not read in Lessons adapters) | Lessons inserts authoring/review events; other services may be writers | Event payload through platform audit/reporting contract | Audit schema, retention and ownership must be agreed centrally; this task does not assign it |

## 5. Взаимодействие с User Service

### 5.1. Откуда берётся Student ID

**Mini App.** Middleware validates Mini App session and Telegram init data through Auth Service, then resolves the Telegram ID through User Service GetByTelegramID; student DTO is placed in request context. Lessons does not establish a student record itself. See [handler.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/handlers/handler.go#L87-L230), [clients.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/clients/clients.go#L80-L200) and [miniapp.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/handlers/miniapp.go#L1-L115).

**Lessons Bot.** Internal bot routes accept Telegram ID and resolve it through User Service before invoking learning services. Student ID remains a User Service identifier. See [internal_bot.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/handlers/internal_bot.go#L1-L99).

**Active status.** Learning service checks the User Service student projection and requires active account status before sensitive learning operations. Course start additionally retrieves learning context and its policy.

### 5.2. Где хранятся assignments and referral context

**Факт.** User Service содержит student repository and staff assignment repository. EnsureCuratorAssigned, GetCourseModePolicy, GetActiveCuratorStaffID live in user-service/internal/repo/student_domain.go; manual assignment and transfer update student_curator_assignments and active conversation membership in a User Service transaction: [student_domain.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/user-service/internal/repo/student_domain.go#L208-L342), [staff_assignments.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/user-service/internal/repo/staff_assignments.go#L11-L80).

Referral codes are created/redeemed in User Service. User's lesson-referral handler validates and returns a target course/lesson reference; raw referral code, referral ownership and assignment mutations are not written into Lessons tables. See [handlers_lesson_referral.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/user-service/internal/httpapi/handlers_lesson_referral.go#L11-L41).

**Факт.** Lessons course start loads User Service learning context (account status, course mode policy and active curator ID). If curator mode is requested and no active curator is present, it calls User Service EnsureCuratorAssignment before beginning the local Lessons transaction. Then Lessons stores curator_staff_id on course_enrollments as a run-level snapshot. See [course_enrollment.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/course_enrollment.go#L36-L280) and [clients.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/clients/clients.go#L100-L145).

**Вывод.** This is deliberately not the same as owning the assignment: current eligibility/assignment and curator access are checked with User Service. Lessons' curator_staff_id column is useful as a historical run snapshot, but should not become an authority for current access.

### 5.3. Локальные копии и cross-database calls

- No Lessons SQL query found against User-owned tables such as students, student_curator_assignments, staff_accounts, staff_roles or referral tables.
- Lessons rows store opaque external IDs (student_id, curator_staff_id, actor_staff_id); no cross-service database FK can be assumed or implemented without a deliberate shared-database contract.
- Lessons uses User DTOs for identity/status/learning context and current assigned-student list; student display metadata is not replicated as an authoritative profile.
- Student cabinet combines User metadata (registration date/unread conversation count) with Lessons-owned course progress: [student_cabinet.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/service/student_cabinet.go#L1-L55).
- Dashboard gets current assigned student IDs/identity aggregates from User Service, then obtains learning-owned aggregates from Lessons: [student_progress_summaries.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/service/student_progress_summaries.go#L1-L45), [dashboard_statistics.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/dashboard_statistics.go#L11-L99).

**Consistency boundary.** User Service curator assignment and Lessons course start are two separate commits. Assignment can be successfully created even if the subsequent Lessons course-run transaction fails. This is a distributed workflow, not a single PostgreSQL transaction. If a business process requires compensation or replay, it must be designed explicitly rather than simulated by shared-database writes.

## 6. External service contracts

The following contracts are evidenced by clients, handlers and internal ACLs; they should be treated as versioned service API, not database-level coupling.

| Caller / dependency | Contract used by Lessons | Purpose / source of truth |
|---|---|---|
| Auth Service → Lessons | Validate staff session; validate Mini App session/init data | Session, staff identity, roles/MFA, Telegram identity from authenticated session |
| Lessons → User Service | GET student by ID / Telegram ID; GET learning-context; POST ensure curator assignment | Current student projection, active state, course policy and optional ensure-current-assignment |
| Lessons → User Service | GET assigned students; POST learning-access validation; POST review-access validation | Current curator roster and authoritative authorization |
| Lessons → User Service | GET dashboard identity statistics | Staff-authorized identity aggregates and student IDs for Lessons-owned aggregates |
| User Service → Lessons | GET published course/lesson metadata; POST progress summary; GET student cabinet; POST privacy export/delete | Referral/course validation, learning aggregates, student cabinet composition, data portability/erasure |
| Lessons → User Service | POST curator-review conversation feedback | Conversation feedback delivery after Lessons review decision commit |
| Lessons → User Service (currently configured as Notifications URL) | POST lesson-completed notification with enrollment-derived idempotency key | External notification/outbox ownership |
| Lessons Bot → Lessons | Internal catalog/course/lesson and learning endpoints | Bot's only boundary to Lessons catalog and learning domain |
| importDOCX → Lessons | POST authoring/import-draft | Narrow authoring capability to create draft course lesson content |
| Lessons → Midvash, then GetBible | Fetch chapter text from external HTTP APIs | External Bible text source; sequential fallback |
| Lessons Bot → Telegram API | Send Telegram content/replies | Transport only; delivery persistence/authorization state is retrieved from User Service |

Sources: [Lessons clients](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/clients/clients.go#L80-L200), [internal ACL](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/handlers/internal_acl.go#L1-L33), [User internal handlers](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/user-service/internal/httpapi/handlers_internal.go#L234-L391), [Lessons Bot LessonsClient](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons_bot/internal/service/lessons_client.go#L13-L197), [Lessons Bot UserClient](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons_bot/internal/service/user_client.go#L14-L175), [Bible HTTP clients](https://github.com/Quantum103/Tele_arch/tree/audit/database-lessons-ownership/lessons/internal/bibletext).

### 6.1. Contracts that should be explicit before schema work

1. **Student identity projection:** stable student ID, account status, and explicit semantics for inactive/deleted students. Do not copy identity tables into Lessons.
2. **Learning context:** course_mode_policy and current eligible curator ID; define freshness/consistency and behavior when User Service is unavailable.
3. **Curator authorization:** separate course-learning and attempt-review access checks; include target enrollment/attempt and make denial semantics stable. Revalidate at the point of review mutation.
4. **Assigned-student projection:** bounded and authorized ID list; define pagination/maximum sizes and snapshot time for dashboard aggregates.
5. **Lesson referral validation:** User Service remains referral owner; Lessons exposes published course/lesson validation without accepting ownership of referral tokens.
6. **Curator review feedback:** idempotency key and replay semantics must survive timeout after the User Service has committed the conversation message.
7. **Lesson completion notification:** idempotent by lesson enrollment ID and durable retry responsibility must be specified. Current Lessons call is after the local transaction.
8. **Privacy export/delete:** exact contract for which learning rows are exported/deleted, retention exceptions, audit retention and cross-service orchestration.
9. **Dashboard progress projection:** versioned DTO with the meaning of counts/statuses, as User Service combines identity scope with Lessons progress summaries.

## 7. Transaction boundaries

### 7.1. Student course start

CourseEnrollmentRepository.Start first resolves current User learning context and may call EnsureCuratorAssignment. It then begins a Lessons transaction, locks an existing active/paused/superseded course-run row where one exists, validates course/lesson publication, allocates run_number, inserts course_enrollments and snapshots all selected course_lessons into course_enrollment_lessons with the exact published lesson_version_id, and commits. [course_enrollment.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/course_enrollment.go#L36-L280).

**Atomic locally:** course-run row and its pinned lesson set are inserted together.

**Not atomic across services:** User Service curator assignment can commit before this transaction.

**Concurrency concern:** when no prior course-run row exists, MAX(run_number)+1 does not itself lock a row for that student/course. Concurrent first starts can race. A DB unique key is needed as a final guard, and the transaction needs an explicit serialization strategy (for example a stable advisory/parent lock or a lockable owner row). A partial unique constraint for “one active run per student” must be designed only after business cardinality is confirmed, because the code supports paused and superseded history.

### 7.2. Student lesson start, progress and completion

Lesson start validates that the lesson/version is either published standalone or present in the selected active course snapshot, locks the course run where applicable, creates lesson_enrollments and retrieves the result in a transaction. Navigation/current-question updates and student reads use the student-scoped repository wrapper. Lesson completion locks the lesson enrollment, checks every question has a saved answer, updates lesson status, conditionally completes the course when all pinned lessons are complete, and commits. [enrollment.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/enrollment.go#L30-L175), [progress.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/progress.go#L212-L328).

### 7.3. Answer submission

AnswerRepository.Submit performs a single explicit transaction:
1. locks lesson_enrollments and checks that the student owns the enrollment;
2. validates course-run status and confirms lesson/version is pinned to the run;
3. verifies the question belongs to the pinned lesson version and selected options belong to that question;
4. returns a prior attempt for a replayed idempotency key where one exists;
5. upserts current student_answers, replaces student_answer_options;
6. updates lesson progress/current question;
7. inserts answer_attempts and answer_attempt_options as attempt snapshot;
8. commits all local writes together.

This is the principal atomic learning write. [submission.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/submission.go#L1-L260).

### 7.4. Curator review

ReviewAttempt resolves the student for the attempt, asks User Service to authorize the curator, begins a system-pool transaction, locks the relevant attempt/enrollment/course, revalidates access, enforces replay/conflict rules, inserts answer_attempt_reviews and audit_events, and for approved answers may complete the course in the same transaction. After commit, needs_revision feedback is forwarded to User Service Conversations. [curator_reviews.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/curator_reviews.go#L14-L206).

**Distributed side effect:** feedback creation is not atomic with the review row. Replay of the same review retries forwarding, so the User Service idempotency contract must be reliable. The User HTTP call while a local transaction is open also increases transaction duration/lock time; the implementation should be reviewed to keep network calls outside DB transactions where practical.

### 7.5. Notifications and outbox boundary

After lesson completion commits, Lessons calls User Service with idempotency key **lesson-completed-{lessonEnrollmentID}**. A failed HTTP call cannot roll back the completed lesson. Retrying the same completion operation retries the notification call, but there is no local transactional outbox in the Lessons repository inspected. [progress.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/progress.go#L212-L328), [notification_client.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/clients/notification_client.go#L1-L36).

**Вывод:** delivery guarantee currently depends on retried client request and/or User Service behavior; there is no evidence here of a guaranteed durable Lessons outbox for this event.

### 7.6. Other transaction groups

- Draft course/category and audit insert share a local transaction.
- Draft lesson/version and question/material creation/update share a transaction; version cloning copies questions, options, criteria, mistakes and Bible links.
- Lesson publication archives previous published version, marks the new version published, enqueues chapter preparation jobs and writes audit event in one transaction.
- Bible chapter caching and Telegraph queue operations use runtime DB operations; claim uses row locking/lease and complete/retry compare the current lease token.
- Student privacy delete removes child answer/review records before enrollments in one transaction; export is a single JSON-building SELECT.

## 8. RLS and security

### 8.1. Role separation and credentials

**Факт.** Bootstrap creates:
- **lessons_runtime**: LOGIN, NOSUPERUSER, NOBYPASSRLS.
- **lessons_system**: LOGIN, NOSUPERUSER, BYPASSRLS.
- dedicated **tele_arch_migrator** role for schema/migration DDL.

Role creation is in [10-create-roles.sh](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/deploy/postgres/init/10-create-roles.sh#L1-L33). Credentials are generated as unique secret files and DSNs, mounted read-only and loaded through env/_FILE configuration: [init-secrets.sh](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/deploy/db-secrets/init-secrets.sh#L1-L58), [config.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/config/config.go#L20-L78).

OpenPool verifies current_user, rolbypassrls and rolsuper against the expected identity at startup: [postgres.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/database/postgres.go#L10-L38). This checks role identity, not object-level grants or RLS policy correctness. The bootstrap script grants database/schema creation privileges to tele_arch_migrator, but does not assign table-level application grants to lessons_runtime or lessons_system; provisioning of their object privileges remains an explicit prerequisite.

### 8.2. RLS context propagation

scoped_pool.go defines private context markers for student/system access. Default access uses runtime pool; explicit withSystemAccess chooses system pool; simultaneous student and system scope is rejected. Student scope starts a transaction and installs app.rls_student_id and app.rls_telegram_id via transaction-local set_config(..., true). Wrapper methods commit or roll back their single-operation transactions. [scoped_pool.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/scoped_pool.go#L14-L221).

An optional integration test with one pooled connection checks that transaction-local GUCs are cleared after commit and rollback: [scoped_pool_integration_test.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/scoped_pool_integration_test.go#L1-L38). It does not validate production RLS policies or grants.

**No Lessons call site for ExecutorFromContext was found.** Repository methods generally pass pgx.Tx explicitly. This is not a finding of nested transaction creation by itself; it means transaction propagation is adapter/local-method based, not a demonstrated shared ambient executor contract.

### 8.3. RLS context spoofing risk

**Факт.** GUC values are ordinary transaction-local custom settings. No signature, MAC, protected context registry or database-side verifier was found in the inspected Lessons code. No Lessons RLS policy DDL exists in the repository to prove what the policies trust.

**Риск.** If the future RLS predicates trust current_setting('app.rls_student_id') or app.rls_telegram_id as authenticated identity, the context is not cryptographically authenticated. It can protect against accidental unscoped queries when correctly installed by repository code, but it does not establish a security boundary against a compromised application process, an injection path that can issue arbitrary SQL, or code that sets another student's GUC. RLS must not be treated as a replacement for authentication/authorization.

**Требования к защите:** authenticated and tamper-resistant RLS context (for example signed/verified context bound to the transaction and relevant identity); no user-controlled raw student ID accepted as trusted DB identity; deny-by-default policies; FORCE ROW LEVEL SECURITY where ownership semantics require it; restrictive runtime grants; negative tests across two student identities and for missing/tampered context; explicit checks for WITH CHECK on writes; security review of security-definer functions and search_path. Exact mechanism is a future design decision, not prescribed by this audit.

### 8.4. System-pool and public schema risks

- lessons_system bypasses all RLS policies. Every call using it must independently enforce caller authorization and use the minimum required data.
- The system-pool CatalogRepository is shared by public catalog and staff authoring — confirmed least-privilege violation described in section 1.
- Curator repositories and dashboard aggregates also use systemPool; application layer and User authorization service therefore carry a large part of the security guarantee.
- Privacy export/delete uses the system-pool dashboard repository and trusts the internal User Service caller contract. The endpoint accepts student_id in its body; trust and authorization are upstream.
- No explicit SET search_path and no schema-qualified SQL table names were found in Lessons adapters. Object resolution depends on connection/default search_path. Future schema should be explicitly qualified or fixed per connection and checked at startup.
- No application-level grant verification, schema version/readiness query, RLS policy verification, or table-owner verification is present in OpenPool.

### 8.5. Readiness

/health/ready checks the database Ping plus Auth, User and Notifications dependency readiness; startup opens and verifies both DB pools. The handler receives runtimePool as its Database ping interface, so its recurring DB check does not demonstrate a live check of the system pool, schema version, grants, or RLS policies. See [handler.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/handlers/handler.go#L160-L183) and [main.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/cmd/main.go#L26-L78).

## 9. Data integrity requirements

### 9.1. Инварианты, уже проверяемые приложением

- Course/category authoring validates basic input shape and status assumptions.
- Draft question creation/update checks that the target lesson version is draft.
- Publication locks the target version/lesson, checks for at least one question and validates choice-question minimum options before publish.
- Course start verifies published course, that every included course lesson has a published version with questions, and that rows inserted into course_enrollment_lessons equal the expected lesson count.
- Course run stores lesson_version_id and position snapshot; lesson start verifies the lesson/version pair belongs to that run.
- Answer submission locks enrollment, checks the active course status, question/version membership and option/question membership.
- Lesson completion requires every question to have a saved student answer.
- Curator review rechecks assignment, ensures attempt is latest, rejects conflicting decisions and keeps review row separate from mutable current answer.
- Telegraph completion/retry is guarded by lease token; stale lease owner cannot acknowledge a new lease.
- Repository error mapping recognizes common PostgreSQL constraint SQLSTATEs, but actual constraints are not present in the checked source tree.

### 9.2. Constraints, которые должны обеспечиваться PostgreSQL

Это requirements для будущей schema design; наличие этих constraints сейчас не доказано.

| Область | Требования к DB constraints / indexes |
|---|---|
| Primary identity | PK for every table; generated IDs and NOT NULL for required ownership/state columns. |
| Category/course | FK courses.category_id → course_categories.id; unique courses.slug; CHECK valid status; indexes for published catalogue ordering. |
| Course structure | FK course_lessons.course_id → courses.id and lesson_id → lessons.id; unique (course_id, lesson_id); unique/order rule for (course_id, position). |
| Lesson/version | FK lesson_versions.lesson_id → lessons.id; unique (lesson_id, version_number); valid version status; partial unique rule for at most one draft and one published version per lesson if that is the intended lifecycle invariant. |
| Questions/materials | FK lesson_questions.lesson_version_id → lesson_versions.id; unique (lesson_version_id, question_number); FK children → question; option/criterion keys and sort positions unique per question where required; CHECK allowed answer_type and rubric weights. |
| Bible links | FK question_bible_passages.question_id → lesson_questions.id and passage_id → bible_passages.id; unique ordered relationship; CHECK chapter/verse ranges and positive positions. |
| Course runs | FK course_enrollments.course_id → courses.id; unique (student_id, course_id, run_number); CHECK positive run number and allowed mode/status. External student_id must remain opaque unless a separately approved shared identity contract exists. |
| Run snapshots | FK course_enrollment_lessons.course_enrollment_id → course_enrollments.id; FK lesson/version pair must be coherent; unique (course_enrollment_id, lesson_id) and unique position within run. |
| Lesson enrollment | FK to the course run where non-null and to lesson/version; composite constraint should ensure lesson_id belongs to lesson_version_id. Unique key for one lesson enrollment per run/version; separate partial uniqueness for standalone lesson enrolments if the product requires it. |
| Current answers | Unique key matching ON CONFLICT (enrollment_id, question_id); FK answer.enrollment_id → lesson_enrollments.id; composite relationship to question/version/enrollment. |
| Answer options | FK to student_answers; FK pair must ensure option belongs to the same question as answer; unique (answer_id, option_id). |
| Attempts | FK attempt.answer_id → student_answers.id and enrollment/version/question relationships; idempotency key unique within its documented scope (normally partial unique (enrollment_id, idempotency_key) WHERE key IS NOT NULL); CHECK allowed processing states and non-negative duration. |
| Attempt options | FK to attempt; option must belong to attempt question; unique (attempt_id, option_id). Submitted text/options and immutable version/question identifiers should not be overwritten after insert. |
| Reviews | FK review.answer_attempt_id → answer_attempts.id; unique (answer_attempt_id) if there is exactly one authoritative final curator decision; CHECK decision enum; no UPDATE path unless explicit correction model exists. External reviewer staff ID remains an opaque User Service ID. |
| Bible chapter cache | Unique key matching upsert semantics, expected (translation, book_id, chapter_number); CHECK valid book/chapter and payload/source metadata. |
| Telegraph links/jobs | Unique stable chapter/content key; CHECK job states, attempt counts, lease token/status pairing, retry timestamps; indexes for due jobs and lease expiry; claim operation must be concurrency-safe. |
| Shared audit | FK/index/check/retention rules must be owned and agreed by platform DB owner; this audit does not prescribe actor FK to an external service identity table. |

**Условие целостности composite relations.** Простого FK по одному ID недостаточно, если вопрос/вариант/версия могут быть связаны с другой версией. Будущая схема должна либо иметь composite unique keys/FKs, либо эквивалентные database-enforced constraints, чтобы запретить несогласованные пары question_id + lesson_version_id, option_id + question_id, lesson_id + lesson_version_id и enrollment_id + version_id.

**Условие идемпотентности.** Код использует ON CONFLICT (slug) для courses и ON CONFLICT (enrollment_id, question_id) для student_answers. Эти statements требуют соответствующего unique/exclusion constraint в реальной БД. Replay по idempotency key также требует DB uniqueness для конкурентных запросов: предварительный SELECT сам по себе гонку не устраняет.

### 9.3. Что пока не гарантируется или требует подтверждения

1. Уникальность run_number при конкурентном первом запуске курса — код считает MAX+1 без lockable row, если история ещё отсутствует.
2. Единственность активного course run per student — алгоритм ищет активную запись и блокирует найденную строку, но не закрывает race на отсутствие строки. Необходимо согласовать точные состояния, включая paused/awaiting_curator.
3. Защита опубликованной версии от изменения вне Go-проверок — в коде есть draft-only guards, но DB trigger/grants preventing UPDATE/DELETE published rows не обнаружены.
4. Согласованность answer/version/question/options и attempt snapshots — проверяется приложением, но DDL не виден; нужны composite constraints.
5. Exactly-once идемпотентность конкурентных повторов submission/review/notification — часть защиты зависит от DB unique indexes и User Service contract.
6. Принципиальный запрет изменения исторических attempt snapshot полей — не обеспечен доказанным DDL; статус evaluation намеренно изменяется.
7. Корректность удаления student learning data при retention/legal audit — privacy cleanup удаляет review/attempt/answer/enrollment rows; audit_events и published content при этом сохраняются. Политика должна быть согласована с User Service и платформенным владельцем аудита.

## 10. Immutable versions and snapshots

### 10.1. Published lesson version

**Факт.** Draft editing and question create/update require lesson_versions.status = draft. A new revision locks lesson, creates a new version, and copies question content, options, criteria, common mistakes and Bible-passage relationships from the selected base version. Publication archives the previous published version and switches the draft to published; course publication can publish draft lessons and course in one transaction. See [lesson_authoring.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/lesson_authoring.go#L1-L506), [lesson_questions.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/lesson_questions.go#L1-L290), [lesson_publication.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/lesson_publication.go#L10-L323).

**Вывод.** Immutability is currently an application convention, not a proven database invariant. Repository guards cover intended application write paths, but no trigger, immutable-row permissions or published-content checksum validation was found.

### 10.2. Course-run snapshot

At Start, every selected lesson is pinned to the then-published lesson_version_id in course_enrollment_lessons. Later publication can archive an older version while old course runs still point to it. This preserves a stable curriculum for an existing run without duplicating all text into the enrollment row. The snapshot is reference-based, so immutability of the referenced version is essential.

### 10.3. Answer and review history

- student_answers is the mutable current/last saved answer per enrollment/question. A later submission replaces text and option selection.
- answer_attempts stores each submitted payload and processing/evaluation metadata. It is not completely immutable: processing_status, evaluation_result, explanation, provider/model, duration/error/completed_at are updated by processing functions. The submitted payload, question/version identity and attempt option snapshot should remain immutable after insert.
- answer_attempt_reviews is a separate final curator decision. Same decision/feedback replay returns the prior row; a conflicting decision for the same attempt is rejected. New corrected response should be a new attempt, not an overwrite of the original attempt.
- Course review completion is computed from all pinned lessons and their latest attempt/review states.

Sources: [submission.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/submission.go#L1-L260), [answer.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/answer.go#L50-L143), [curator_reviews.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/repo/curator_reviews.go#L14-L206).

## 11. Архитектурные проблемы и наблюдаемые риски

| Приоритет | Наблюдение | Риск / последствия |
|---|---|---|
| Critical | CatalogRepository uses lessons_system/BYPASSRLS for both public catalog and staff authoring. | Public read traffic unnecessarily bypasses RLS; privilege boundary is broader than required. |
| Critical | RLS context is unsigned custom GUC; policies/DDL are absent. | GUC-based RLS would not authenticate identity against malicious SQL or compromised service code. |
| High | No Lessons schema/migrations/constraints are in repository; db/migrations has only .gitkeep. | Application expects schema and constraints that cannot be reproducibly provisioned/tested from this codebase yet. |
| High | No schema-qualified table names or explicit search_path setup. | Name resolution can vary with DSN/database defaults; future schema separation may produce collisions or accidental resolution. |
| High | Lessons System pool is BYPASSRLS, while Curator, dashboard, privacy and catalog reads depend strongly on application/internal ACL. | A missed handler authorization or compromised internal caller can access cross-student data. |
| High | Course run allocation uses MAX(run_number)+1 and active-run check without a lockable row when no run exists. | Concurrent requests may allocate conflicting run numbers or duplicate active runs unless DB uniqueness/serialization exists. |
| High | Published immutability is guarded in repository logic, not proven at DB boundary. | Direct SQL, future adapter path or overly broad grant could mutate historical learning content. |
| Medium | Answer evaluation methods and Telegraph job claim/complete/retry exist, but no corresponding consumer is registered in Lessons cmd/main.go. | Persisted attempts/jobs may remain pending unless an external worker exists; deployment/ownership of that worker is an open contract. |
| Medium | Completion notification and curator review feedback are sent after local DB commit, not atomically with it. | Local commit can succeed while remote side effect fails; retry/idempotency and observability must be durable. |
| Medium | User curator assignment may be committed before local course-start transaction. | Assignment can exist without successful course run; distributed workflow semantics/compensation must be accepted. |
| Medium | Curator review repository makes User authorization HTTP calls in the review flow, including while transaction/locks may be held. | Longer transaction duration and dependency latency under row locks. |
| Medium | Runtime readiness probes runtime Ping and downstream services, not verified schema/grants/policies/system-pool health. | Service can report ready while DB schema/security prerequisites are incomplete or system-pool is degraded after startup. |
| Low | scoped_pool comments retain legacy bible_runtime/bible_system role names while actual configuration is lessons_runtime/lessons_system. | Confusing operational/security documentation. |
| Low | lessons/README.md and deploy/README.md contain stale statements about migration/bootstrap/health expectations relative to current Compose/bootstrap files. | Operators may provision or reason about the service using outdated deployment assumptions. |

### Additional observations

- No direct PostgreSQL access from Lessons Bot was found. It calls Lessons HTTP for learning/catalog and User Service HTTP for student identity, conversation and durable Telegram deliveries: [lessons_client.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons_bot/internal/service/lessons_client.go#L13-L197), [user_client.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons_bot/internal/service/user_client.go#L14-L175).
- Lessons Bot's UpdateWorkerPool is a Telegram update execution pool, not a consumer of Lessons' answer-evaluation or Telegraph-job tables. Student delivery worker operates through User Service queue contracts: [delivery_worker.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons_bot/internal/handlers/delivery_worker.go#L21-L175).
- The chapter-links adapter in Lessons Bot only reads URLs already prepared by Lessons; it does not write Telegraph link/job rows: [chapter_links.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons_bot/internal/handlers/chapter_links.go#L13-L65).
- Current Compose config points NOTIFICATIONS_SERVICE_URL to User Service at port 8082; there is no separate notification DB connection in Lessons: [docker-compose.yml](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/docker-compose.yml#L239-L272), [notification_client.go](https://github.com/Quantum103/Tele_arch/blob/audit/database-lessons-ownership/lessons/internal/clients/notification_client.go#L1-L36).

## 12. Рекомендации по будущим миграциям

Ниже — безопасный порядок проектирования. Это не выполненные изменения и не решение за владельца платформенных таблиц.

1. **Сначала зафиксировать data ownership contract.** Подтвердить Lessons-owned groups из разделов 2/4; оставить student identity/curator assignment/referral/Telegram delivery в User Service; отдельно согласовать audit_events как shared platform resource.
2. **Составить authoritative schema inventory.** Получить live pg_catalog/information_schema snapshot целевой БД и сравнить с 23 source references. Установить фактическую schema name, owners, constraints/indexes, RLS policy list, grants and triggers. Не считать public подтверждённым до introspection.
3. **Утвердить DDL graph and composite keys.** Начать с PK/FK/unique/check constraints из раздела 9; отдельно проверить composite consistency between lesson/version/question/option and enrollment snapshot.
4. **Сделать run creation safe under concurrency.** Зафиксировать правило одного активного запуска и допустимые статусы; только после этого выбрать unique indexes/partial indexes плюс явную serialization strategy for run_number.
5. **Закрепить DB-level immutability.** Определить owner/runtime privileges, запрещающие изменять published lesson_versions and pinned content snapshots; обеспечить mutable evaluation metadata отдельно от неизменяемого submitted attempt payload.
6. **Проектировать grants по adapter access path.** Runtime role получает минимальный CRUD, необходимый student-scoped reads/writes; system role — только действительно staff/admin/aggregate/privacy operations. Перевести public CatalogRepository на non-BYPASS read path до production schema hardening; staff writes отделить от public reads.
7. **Спроектировать и испытать защищённый RLS context.** Не полагаться на неподписанный GUC как на аутентификацию. Включить RLS policy tests для отсутствующего, чужого, tampered и корректного context, включая WITH CHECK.
8. **Зафиксировать search_path.** Предпочтительно schema-qualify application SQL; иначе установить и проверить безопасный фиксированный search_path для каждой роли/пула.
9. **Определить надежные side-effect semantics.** Для lesson completion и curator feedback задокументировать transactional outbox/consumer owner, idempotency retention, retry/dead-letter and reconciliation. Отдельно назначить владельца answer evaluator и Telegraph job consumer.
10. **Сделать readiness отражением DB prerequisites.** После появления schema проверять совместимую migration version, роли/grants/policies and both required pools, не раскрывая secrets.
11. **Обновить документацию после решения платформенного владельца.** Синхронизировать Lessons/Deploy README с фактическим Compose/bootstrap/migrator workflow; не менять другие агентские документы в рамках этого audit PR.

## 13. Открытые вопросы

1. Какая schema является целевой для Lessons — public или выделенная lessons schema? Сейчас source SQL unqualified, а live DB не исследована.
2. Где находится authoritative DDL для 23 таблиц и кто владелец initial provisioning? В этом branch нет миграций Lessons.
3. Кто утверждает и изменяет grants для lessons_runtime/lessons_system, и какие именно tables/columns будут доступны ролям?
4. Есть ли production RLS policies вне репозитория? Если да, как они проверяют authenticated context and write WITH CHECK?
5. Будет ли публичный каталог переведён на runtime/non-BYPASS pool, а staff authoring — выделен в привилегированный adapter?
6. Каково точное бизнес-правило cardinality для active/paused course runs и standalone lesson enrollments?
7. Как гарантируется уникальность run_number and idempotency key under concurrent requests?
8. Как защищаются published versions and attempt payload snapshots от прямого UPDATE/DELETE вне repository path?
9. Где размещаются consumers для answer evaluation (MarkAttemptRunning/CompleteEvaluation/FailAttempt) и для bible_chapter_telegraph_jobs? Как обеспечиваются retry, lease recovery and observability?
10. Кто гарантирует retry/outbox delivery для lesson-completed event и curator-review feedback после локального commit?
11. Подтверждает ли User Service internal API стабильную семантику актуальности curator assignment и access validation во время долгих review операций?
12. Какой retention/legal policy применяется к удалению student learning rows, review decisions and shared audit_events?
13. Требуется ли database FK на внешние student/staff ID? По текущему разбиению сервисов такой FK не предполагается; это должно оставаться осознанным решением, а не случайным ограничением общей БД.
14. Нужно ли в будущем reviewer display-name enrichment получать через User Service staff projection? Сейчас curator answer query возвращает NULL для reviewer display name.
15. Нужен ли DB-level uniqueness for one review per attempt and how will correction/re-review be modeled if product later permits it?

---

## Итог аудита

**Подтверждённая граница владения:** Lessons владеет 23 observed learning/catalog/Bible-preparation table references; User Service остаётся владельцем student identity, current curator assignment, referrals, conversation and durable Telegram delivery state. Никаких оснований переносить student identity или curator assignments в Lessons не обнаружено.

**Блокирующие для проектирования доменной схемы темы:** отсутствие versioned Lessons DDL in repo; неизвестные live constraints/policies/grants; public catalog access over system BYPASSRLS pool; unsigned GUC-based RLS context; application-only published-version immutability; concurrency/idempotency gaps to be enforced at database boundary; unassigned ownership/runtime for answer evaluator and Telegraph job consumer; post-commit cross-service side effects.

Аудит статический: live PostgreSQL catalog, data, policies and grants не проверялись; миграции/DDL/код не запускались и не менялись.
