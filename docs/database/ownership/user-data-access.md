# User Service: аудит владения данными и доступа к PostgreSQL

**Исследуемый commit:** [dcfe8ea99aa36eaaa46e97fda21734268d293ce1](https://github.com/Quantum103/Tele_arch/commit/dcfe8ea99aa36eaaa46e97fda21734268d293ce1)
**Базовая ветка:** integration/postgresql-foundation
**Рабочая ветка:** audit/database-user-ownership
**Метод:** статический анализ исходного кода, SQL в Go-репозиториях, конфигурации, HTTP-контрактов и имеющихся database-документов.
**Ограничение доказательств:** к живому PostgreSQL-каталогу в рамках аудита доступа не было; наличие таблиц, grants, RLS policies и фактического search_path в развернутой БД не подтверждалось.

## 1. User Service data responsibility

### CONFIRMED FACT — фактические границы

User Service реализует не только профиль пользователя, но и самостоятельный бизнес-контекст, включающий:

- идентичность и профиль ученика, состояние учетной записи ученика, метки и настройки режима взаимодействия;
- историю назначения куратора и проверку доступа к ученику;
- обычные и lesson-specific referral codes;
- staff business-функции, локальные бизнес-роли и их назначения;
- связь Telegram с сотрудником и одноразовые токены привязки;
- разговоры, участников, сообщения, отметки прочтения и состояния ожидания ответа;
- долговечную доставку сообщений и staff event notifications;
- дедупликацию Telegram updates для двух bot callers;
- аудит staff HTTP-запросов и часть бизнес-аудита.

Основные реализации находятся в пакетах repository, service, httpapi, clients, config и database. Точка сборки соединяет два PostgreSQL pool и Auth/Lessons HTTP clients: [cmd/main.go, строки 24–65](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/cmd/main.go#L24-L65).

### OBSERVATION — отличие от заявленной архитектуры

README описывает User как владельца student/staff profiles, local staff roles, curator assignments, referrals, Telegram bindings, conversations и notification data; также заявляет, что User не запрашивает базу Auth напрямую. Последнее утверждение не соответствует фактическому SQL: User читает и изменяет строки Auth-owned staff account, а также читает и изменяет таблицы ролей. См. [User README, строки 5–11](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/README.md#L5-L11) и фактические запросы в разделах 2 и 5.

### Границы, подтверждённые кодом

| Категория | Фактическая роль User Service | Статус границы |
|---|---|---|
| Student identity | Создает, читает, обновляет и удаляет student profile. | Собственный контекст User. |
| Curator assignment | Создает и завершает назначения; проверяет активного куратора; синхронно меняет связанные conversation participants/deliveries. | Собственный бизнес-контекст User, но использует Auth staff/roles. |
| Staff business profile | Показывает staff summary, читает часть полей аккаунта, обновляет Telegram-поля в staff_accounts. | Смешанная физическая запись с Auth. |
| Staff authentication | Валидирует сессию через Auth; credentials/MFA/session SQL в User не найден. | API-контракт с Auth, но User читает некоторые auth-поля из таблицы напрямую. |
| Staff authorization/roles | User назначает и отзывает роли; Auth читает те же роли для выдачи identity/permissions. | Фактический совместный доступ, требующий решения на платформенном этапе. |
| Referrals | Хранит staff referral identifiers/HMAC и связывает их с curator assignment; lesson metadata проверяет через Lessons HTTP. | В основном User; course/lesson IDs принадлежат внешнему контексту. |
| Telegram identity/linking | Student Telegram identity хранится в students; staff linking token принадлежит User, а staff Telegram ID записывается в staff_accounts. | Разделенная ответственность на одной staff row. |
| Conversations | Ведет conversation lifecycle, membership, messages, reads и response waits. | User. |
| Notification delivery | Хранит две delivery queues и обрабатывает state transitions; bot выполняет отправку через внутренние endpoints. | User хранит delivery state; внешний bot исполняет доставку. |
| Audit events | Ведет staff HTTP audit отдельно, но также пишет и удаляет generic audit_events, которые используются другими сервисами. | Подтвержденный конфликт общего ресурса. |

Основание по структуре модели: [ERD User domain, строки 73–186](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/docs/database/erd.md#L73-L186). Полная SQL-инвентаризация User Service в ранее созданной карте БД: [database audit, строки 60–83](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/docs/database/audit.md#L60-L83).

## 2. Полный список таблиц

### 2.1 Методика и schema qualification

В исходном коде найдено **20 уникальных SQL-таблиц**, непосредственно используемых репозиториями User Service. SQL преимущественно записан непосредственно в Go-коде как статические SQL-строки. В изученных пакетах не обнаружен ORM или отдельный SQL query-builder, который формировал бы имена таблиц.

Большинство запросов обращается к таблицам без schema qualification. Часть запросов явно использует префикс public. Поэтому ниже указывается:
- **public явно** — имя квалифицировано в SQL как public.table;
- **не квалифицировано** — запрос не фиксирует схему; public является ожидаемым размещением в текущей документации, но фактическую схему развернутой БД статический аудит не доказывает.

В репозитории есть migration runner/bootstrap foundation, но каталог db/migrations на исследуемом commit содержит только .gitkeep: domain DDL для перечисленных таблиц, их политик и grants в этом снимке не обнаружено. Нельзя считать ERD доказательством уже развернутой схемы. См. [database audit, строки 7–20 и 138–155](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/docs/database/audit.md#L7-L20), [ERD, строки 186–190](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/docs/database/erd.md#L186-L190).

### 2.2 Инвентаризация

| № | Таблица | Schema в SQL | Назначение и используемые данные |
|---:|---|---|---|
| 1 | students | Не квалифицирована | Student ID, Telegram ID, display name, Telegram username, preferred name, account_status, registration/activity timestamps, staff_label, course_mode_policy. |
| 2 | student_curator_assignments | Не квалифицирована и public.* в отдельных запросах | История назначений: student_id, curator_staff_id, assigned_by_staff_id, status, assigned_at, ended_at. |
| 3 | staff_accounts | Не квалифицирована и public.* | Auth-issued staff ID, display_name, email, account_status, must_change_password, MFA indicator, Telegram ID/username, timestamps. User меняет отдельные поля той же строки. |
| 4 | staff_roles | Не квалифицирована и public.* | Справочник ролей: id, role_code. |
| 5 | staff_role_assignments | Не квалифицирована и public.* | Связь сотрудника с ролью: staff_id, role_id, granted_by_staff_id, revoked_at. |
| 6 | staff_referral_codes | Не квалифицирована | Обычный и curator-only referral code, legacy code/HMAC, staff_id, created_at. |
| 7 | staff_lesson_referral_codes | Не квалифицирована | Staff invitation token HMAC, staff_id, course_id, lesson_id, created_at. Содержит ID курса/урока, но не их контент. |
| 8 | staff_telegram_link_tokens | Не квалифицирована | Хеш одноразового linking token, staff_id, expiry и consumed_at. |
| 9 | staff_notification_preferences | Не квалифицирована и public.* | Notification/reminder flags, timezone, quiet hours, unread reminder interval, updated_at. |
| 10 | staff_event_notification_deliveries | public.* в worker/enqueue SQL, иначе встречаются обращения без префикса | Staff event delivery/outbox: event type, recipient, student/enrollment/conversation/message references, status, attempts, lease, retry/error timestamps. |
| 11 | staff_audit_events | public | HTTP/security audit: actor, action, outcome, method/path/status, source IP, user agent, occurred_at. |
| 12 | conversations | Не квалифицирована и public.* | Conversation по student, assigned curator, status и timestamps. |
| 13 | conversation_participants | Не квалифицирована и public.* | Student/staff membership, joined_at, left_at, last_read_at. |
| 14 | conversation_messages | Не квалифицирована и public.* | Сообщения, sender/participant, type, text, Telegram message metadata, client/idempotency metadata, created_at. |
| 15 | conversation_message_reads | Не квалифицирована и public.* | Message/participant/conversation read markers и read timestamps. |
| 16 | conversation_message_deliveries | Не квалифицирована и public.* | Message delivery queue: channel, recipient, status, attempt count, lease, retry/error data, response-wait references. |
| 17 | conversation_response_waits | Не квалифицирована и public.* | Ожидание ответа куратора, generation, reminder schedule, responded_at, related message/conversation/curator. |
| 18 | student_chat_modes | Не квалифицирована | Per-student chat_mode_enabled/lesson_mode_enabled и updated_at. |
| 19 | telegram_update_receipts | public | Дедупликация Telegram updates: bot_key, update_id, processing_token, lease_until, processed_at. |
| 20 | audit_events | Не квалифицирована | Общий бизнес-аудит: actor_staff_id, action, entity_type/entity_id, details. User вставляет записи и удаляет student-related записи; Auth и Lessons используют то же имя таблицы. |

**Таблицы Lessons Service** (courses, lessons, course_enrollments, course_enrollment_lessons, lesson_enrollments, student_answers, answer_attempts, answer_attempt_reviews и другие learning tables) в SQL-репозиториях User Service не обнаружены. Course ID, lesson ID и lesson_enrollment ID используются User как значения внешних контрактов, но это не прямое чтение таблиц Lessons. SQL Lessons для прогресса и privacy находится в отдельном bounded context: [Lessons progress repository](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/lessons/internal/repo/student_progress_summaries.go#L11-L115), [Lessons privacy repository](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/lessons/internal/repo/student_privacy.go#L11-L106).

## 3. CRUD matrix

Обозначения: R — SELECT/read; I — INSERT; U — UPDATE/UPSERT; D — DELETE. Здесь указаны операции, найденные в приложенческом SQL User Service. SQL-функции PostgreSQL, определения которых отсутствуют в репозитории, отдельно помечены.

| Таблица | User CRUD | Основные источники SQL / функции | Транзакционная граница |
|---|---|---|---|
| students | R / I / U / D | student.go: Create, GetByTelegramID; student_domain.go: EnsureByTelegramID, GetByID, UpdateProfile, GetCourseModePolicy; staff_students.go: ListStudentsForStaff, SetStudentLabel; student_privacy.go: DeletePersonalData. | Scoped per-operation tx для scopedPool; явные tx при регистрации, label update и privacy deletion. |
| student_curator_assignments | R / I / U / D | staff_assignments.go: AssignStudentCurator, assignStudentCuratorTx, EndStudentCuratorAssignment; staff_referral.go: AssignStudentByReferral, AssignStudentByLessonReferral; conversations.go: currentCuratorTx/ensureCoordinatorAssignedTx; read/authorization repositories. | В основном внутри транзакции назначения, referral redemption или conversation operation; DELETE — privacy deletion. |
| staff_accounts | R / U | staff_accounts.go: ListStaffAccounts; staff_students.go; staff_dashboard.go; staff_telegram.go: GetBindingStatus, BindTelegramAccount, FindByTelegramID; staff_account_activation.go: ActivateProvisionedStaffAccount; staff referral/assignment/notification SQL joins. | ActivateProvisionedStaffAccount и BindTelegramAccount выполняются в явной tx. Большинство чтений — через system pool. |
| staff_roles | R | staff_accounts.go, staff_assignments.go, staff_roles.go, staff_referral.go, staff_telegram.go, staff_students.go, conversations.go, delivery authorization/claim, notification repositories. | Чтения в tx вместе с проверкой actor/target и записью связанного бизнес-состояния. |
| staff_role_assignments | R / I / U | staff_roles.go: AssignStaffRole / RevokeStaffRole; staff_account_activation.go; staff_assignments.go; authorization and notification queries. | INSERT/UPDATE и audit insert объединены в одну tx; активация сотрудника также tx. |
| staff_referral_codes | R / I / U | staff_referral.go: BackfillLegacyReferralCodes, GetReferralCode, GetOrCreateReferralCode, AssignStudentByReferral. | Backfill, create, redemption — явные транзакции с row locks. |
| staff_lesson_referral_codes | R / I | staff_referral.go: CreateLessonReferralCode, GetLessonReferralTarget, AssignStudentByLessonReferral. | Create/redemption — явная tx; published target проверяется отдельным HTTP call до DB write. |
| staff_telegram_link_tokens | R / I / U / D | staff_telegram.go: IssueLinkToken, BindTelegramAccount. | Вставка/удаление старых токенов и потребление токена при привязке находятся в явных tx. |
| staff_notification_preferences | R / I / U | staff_notifications_preferences.go: Get/UpdateNotificationPreferences; staff_notifications_reminders.go: Get/SetUnreadMessageReminderInterval; joins в delivery workers. | Preference update и связанные изменения delivery/reminder rows в одной tx. |
| staff_event_notification_deliveries | R / I / U / D | staff_event_notifications.go: ClaimDueStaffEventNotification, MarkSent/Defer/Retry/Failed/Cancelled, EnqueueStudentLessonCompleted; authorization; student_privacy.go. | Claim и sent state могут быть tx; каждое retry/fail/update имеет отдельную операцию; enqueue — один SQL statement. |
| staff_audit_events | R / I | staff_audit_events.go: ListStaffAuditEvents; staff_audit_writer.go: RecordStaffAudit. | Отдельный INSERT после завершения HTTP handler; не входит в исходную бизнес-транзакцию. |
| conversations | R / I / U / D | conversations.go: Get/Create/Ensure; staff_assignments.go: assignStudentCuratorTx/EndStudentCuratorAssignment; conversation_messages.go; conversation_history.go; student_privacy.go. | Create/ensure, curator switch, send-message и privacy delete — явные tx. |
| conversation_participants | R / I / U / D | conversations.go: getOrCreateConversationTx; staff_assignments.go: curator reassignment/end; conversation_history.go; conversation_reads.go; student_privacy.go. | Membership/read-state mutations выполняются в транзакциях conversation/assignment. |
| conversation_messages | R / I / D | conversation_messages.go: student/miniapp/curator message creation and history; conversation_history.go; delivery/notification joins; student_privacy.go. UPDATE сообщения в просмотренных SQL-репозиториях не обнаружен. | Вставка сообщения, timestamp conversation и enqueue delivery выполняются совместно в tx. |
| conversation_message_reads | R / I / D | conversation_reads.go: markRead/unread counts; staff_assignments.go: curator reassignment pre-populates read rows; history/delivery/notification queries; student_privacy.go. | Read markers и participant last_read_at меняются в одной tx. |
| conversation_message_deliveries | R / I / U / D | conversation_messages.go; conversation_delivery_claim/authorization/success/failure/retry/state; staff_assignments.go; notification preference/restore; student_privacy.go. | Message enqueue, claim, send/fail/retry, reassignment, preference change группируют связанные изменения локальными tx. |
| conversation_response_waits | R / I / U / D | conversation_messages.go: scheduleResponseWaitTasksTx; conversation_delivery_success.go; staff_notifications_preferences.go; staff_assignments.go; delivery authorization; student_privacy.go. | Создание/обновление wait и reminder deliveries обычно делаются в одной tx. |
| student_chat_modes | R / I / U / D | conversation_modes.go: SetStudentChatMode, SetStudentLessonMode, LeaveStudentInteraction, IsStudentChatMode; student_privacy.go. | Mode changes и связанные cancellation/wakeup delivery SQL выполняются в одной операции; privacy delete — tx. |
| telegram_update_receipts | R / I / U; cleanup DELETE — через DB function | telegram_update_receipts.go: ClaimUpdate, MarkUpdateProcessed, ReleaseUpdateClaim, pruneExpired. | Claim/upsert и проверки осуществляются отдельными запросами; cleanup вызывает public.prune_telegram_update_receipts(). |
| audit_events | I / D; SELECT в User не обнаружен | staff_account_activation.go; staff_assignments.go; staff_roles.go; staff_students.go; student_privacy.go. | Бизнес-audit INSERT включен в tx изменения роли/назначения/label/активации; student-related DELETE — в tx удаления данных. |

### Дополнительные детали DML

- Student registration использует SELECT FOR UPDATE, INSERT ... ON CONFLICT DO NOTHING, затем повторное чтение и UPDATE профиля/last activity в одной транзакции: [student_domain.go, строки 13–119](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/repo/student_domain.go#L13-L119).
- Curator assignment меняет assignment history, active conversation curator, participants, read markers, pending deliveries, response waits и audit event в одной локальной транзакции: [staff_assignments.go, строки 54–108](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/repo/staff_assignments.go#L54-L108).
- Student privacy erase удаляет зависимые User records, включая student rows, staff event deliveries и generic audit_events с entity_type='student': [student_privacy.go, строки 37–55](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/repo/student_privacy.go#L37-L55).
- Telegram update pruning вызывает SQL-функцию, тело которой в изученном исходном дереве отсутствует. Поэтому физическое поведение, SECURITY DEFINER, search_path и точный перечень удаляемых строк этой функции не подтверждены: [telegram_update_receipts.go, строки 132–143](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/repo/telegram_update_receipts.go#L132-L143).

## 4. Матрица владения и доступа

Таблица ниже описывает фактических читателей/писателей по исходному коду, а не утверждает окончательную архитектурную собственность. Другие сервисы, которые лишь передают идентификаторы через API, не считаются прямыми DB-читателями.

| Таблица / группа | Вероятный бизнес-владелец (не окончательное решение) | User Service | Auth Service | Lessons Service / другие callers | Конфликт |
|---|---|---|---|---|---|
| students | User | R/I/U/D | Нет прямого SQL по найденным репозиториям Auth | Lessons получает profile/identity через User API; bot вызывает User API | Нет подтвержденного прямого DB-конфликта. |
| student_curator_assignments | User | R/I/U/D | Нет прямых CRUD-запросов в исследованных Auth repositories | Lessons запрашивает curator context/access через User API | Бизнес-назначение централизовано в User; User напрямую джойнится к Auth roles/accounts. |
| staff_accounts | Разделение Auth account и User business profile должно быть решено отдельно | R/U; User обновляет account_status при activation и Telegram-поля при bind | R/I/U; создает account, credentials, MFA/session/account status | Lessons получает StaffIdentity из Auth API и ID через User contracts | **Критический split-write одной физической таблицы.** |
| staff_roles | Не установлен; User использует как business role catalogue, Auth — как источник auth claims | R | R | Lessons получает роли в Auth-identity, а не SQL | Shared reads; физический owner не закреплен API. |
| staff_role_assignments | Вероятно, business role assignment в User, но Auth критически зависит от него при session validation | R/I/U | R | Lessons использует Auth claims и User authorization API | User — writer, Auth — security-sensitive reader; контракт ownership/read model не определен. |
| staff_referral_codes | User | R/I/U | Нет прямых запросов в проверенных Auth repositories | Student bot вызывает User redeem API | Нет прямого конфликтующего writer. |
| staff_lesson_referral_codes | User для referral mapping | R/I | Нет | Lessons подтверждает course/lesson publication через HTTP | Нет прямого SQL-конфликта; User хранит IDs из Lessons. |
| staff_telegram_link_tokens | User | R/I/U/D | Нет | notifications bot вызывает User binding API | Нет прямого DB-конфликта. |
| staff_notification_preferences | User | R/I/U | Нет в найденных Auth SQL | notifications bot читает/обновляет через User API | Нет прямого DB-конфликта. |
| staff_event_notification_deliveries | User | R/I/U/D | Нет | Lessons посылает completion event; notifications bot вызывает claim/authorize/complete/fail API | User владеет storage; caller/dispatcher не должен напрямую обращаться к таблице. |
| staff_audit_events | User | R/I | Нет | HTTP audit создается User middleware | User-owned, отдельная от generic audit_events. |
| conversations / participants / messages / reads / response_waits / student_chat_modes | User | R/I/U/D | Нет прямого SQL | Lessons Bot и Notifications Bot работают через User internal API; Lessons может инициировать review feedback через API | Нет прямого cross-service SQL, но это API критичный для ботов и Lessons. |
| conversation_message_deliveries | User | R/I/U/D | Нет | Student bot/notifications bot работают через User worker endpoints | User-owned delivery state; Telegram transport снаружи. |
| telegram_update_receipts | User | R/I/U, prune via DB function | Нет | Student bot и Notifications bot claim/complete/release через User API | User-owned deduplication state. |
| audit_events | Общий ресурс, владелец не установлен | I/D | I/R | Lessons также использует unqualified audit_events по database audit | **Критический shared-table conflict:** три сервиса взаимодействуют с общей таблицей. |

### Классификация по типу данных

1. **Student identity — User.** User создает/обновляет профиль; Auth проверяет Mini App session/Telegram identity и передает TelegramID через auth client, а Lessons получает student data через User API.
2. **Curator assignment — User.** User ведет историю назначений и связанные conversation rows. Lessons не меняет эту таблицу напрямую, вызывает User endpoints.
3. **Staff business profile — смешанная физическая модель.** User обслуживает display/list/dashboard и Telegram link operations; при этом часть полей находится в общей строке staff_accounts.
4. **Staff authentication — Auth.** Auth владеет password hash, MFA challenges/recovery/rotation, sessions и credential operations. User не обнаруживает собственной SQL-реализации credential/MFA/session lifecycle.
5. **Staff authorization/roles — совместный доступ.** User writes role assignments; Auth consumes role assignment для login/session identity. Это не должно считаться разрешенным окончательным совместным ownership только потому, что так работает код.
6. **Referrals — User.** Referral token/HMAC и assignment redemption принадлежат User; published lesson existence и metadata приходят от Lessons API.
7. **Telegram identity/linking — разделено.** Student Telegram identity в User; linking process/token в User; staff TelegramID/username физически записываются User в staff_accounts, которую Auth использует для account/session validation.
8. **Conversations — User.** Lifecycle, message storage, read state, response waits — User; bots используют API.
9. **Notification delivery — User.** Два durable delivery stores находятся в User; transport/bot выполняет внешний worker caller.
10. **Audit events — разделены не полностью.** staff_audit_events — отдельная User таблица; generic audit_events используется Auth, User и Lessons.

ERD прямо отмечает, что staff IDs выданы Auth, а текущее чтение Auth-owned staff_accounts/role tables User является известным cross-domain gap: [ERD, строки 73–75](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/docs/database/erd.md#L73-L75).

## 5. Зависимости от Auth

### 5.1 Прямые обращения User к данным Auth

**staff_accounts**
- User читает account ID, display name, email, account_status, must_change_password, MFA indicator и Telegram metadata в staff listing, dashboard, assignment, referral, notification и Telegram linking SQL.
- User пишет account_status при активации provisioned account: [staff_account_activation.go, строки 14–83](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/repo/staff_account_activation.go#L14-L83).
- User пишет telegram_id/telegram_username и updated_at при linking: [staff_telegram.go, строки 96–156](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/repo/staff_telegram.go#L96-L156).
- User не вставляет staff account row при обычном provisioning: запись создает Auth internal operation.
- User не обновляет password_hash, MFA state, auth_version или sessions SQL по найденным repository запросам.

**staff_roles**
- User читает id/role_code при проверках прав и назначении/отзыве роли.
- Auth читает role_code при построении staff identity/claims.

**staff_role_assignments**
- User читает активные role assignments; вставляет назначение и отзывает его через revoked_at: [staff_roles.go, строки 11–31](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/repo/staff_roles.go#L11-L31).
- Auth читает назначение роли для credentials/session identity. Например, Auth repositories присоединяют staff_role_assignments к staff_roles при credential lookups/session validation: [Auth staff_auth.go, строки 29–110 и 182–205](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/auth-service/internal/repo/staff_auth.go#L29-L110).

**audit_events**
- User создает события активации аккаунта, изменения staff role, curator assignment и student label.
- User privacy deletion удаляет строки с entity_type='student' и заданным student entity_id.
- Auth создает audit события password/session/account/MFA операций и читает недавние MFA reset events: [Auth staff_auth.go, строки 113–158 и 333–443](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/auth-service/internal/repo/staff_auth.go#L113-L158), [Auth staff_admin.go, строки 204–322](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/auth-service/internal/repo/staff_admin.go#L204-L322).

### 5.2 Реальные внутренние API Auth

| Направление | Интерфейс | Данные | Поведение при недоступности |
|---|---|---|---|
| User → Auth | POST /internal/v1/auth/session/validate | session_token; ответ staff_id, display_name, email, roles, expiry, must_change_password, MFA state. | Auth client timeout 5 секунд; ошибки сети/5xx mapped в ErrUnavailable; endpoint не выполняется локально. |
| User → Auth | POST /internal/v1/auth/miniapp/session/validate | session_token и Telegram init_data; ответ Telegram identity. | Не проходит Mini App authentication при недоступности Auth. |
| User → Auth | POST /internal/v1/auth/miniapp/sessions/revoke-user | telegram_id; revoke Mini App sessions. | Privacy deletion прекращается до дальнейших шагов, возвращается unavailable. |
| User → Auth | POST /internal/v1/auth/staff/accounts/provision | display_name, email; ответ staff_id, temporary_password, inactive status. | Создание staff прекращается, если Auth unavailable. |
| User → Auth | POST /internal/v1/auth/staff/accounts/{id}/password/reset | actor_staff_id; ответ temporary password. | Сервис возвращает dependency error. |
| User → Auth | PATCH /internal/v1/auth/staff/accounts/{id}/status | actor_staff_id, account_status. | Статус меняется только Auth API. |
| User → Auth | POST /internal/v1/auth/staff/accounts/{id}/mfa/reset | actor/session/password/TOTP/confirmation/reason. | MFA reset выполняет Auth; User только вызывает endpoint. |
| User → Auth | GET /health/ready | readiness | User readiness требует доступность Auth. |

Клиент и точные пути: [auth/client.go, строки 17–84](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/clients/auth/client.go#L17-L84), [auth/staff_lifecycle.go, строки 18–103](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/clients/auth/staff_lifecycle.go#L18-L103).

### 5.3 Provisioning — двухсервисная saga

User StaffManagementService сначала вызывает Auth ProvisionStaffAccount, который создаёт неактивную учетную запись с credentials. Затем User активирует provisioned account, назначает первую business role и переводит account_status в active внутри своей DB-транзакции. Комментарий в коде явно описывает такую saga и оставляет Auth account inactive, если второй шаг неуспешен: [staff_management.go, строки 108–145](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/service/staff_management.go#L108-L145).

**OBSERVATION:** это безопаснее, чем хранить password/MFA в User, но физическое поле account_status обновляют оба сервиса. В итоге ownership account lifecycle по коду не является исключительным.

### 5.4 Архитектурный вывод по Auth

- Credentials, MFA, sessions, authentication validation и password reset — фактически Auth.
- Staff business role assignment реализован в User, но Auth читает данные при принятии решений об аутентификации/claims.
- User-owned business profile необходимо отделить от security account. Нельзя просто выдать User право UPDATE всей staff_accounts, потому что она содержит authentication state.
- Telegram binding следует считать User business operation, но текущая запись хранится в Auth account row.
- audit_events не может быть молча объявлена таблицей одного сервиса: ее используют несколько bounded contexts.

## 6. Зависимости от Lessons

### 6.1 Прямого SQL-доступа к Lessons-таблицам не обнаружено

В User repository tree нет SQL к courses, lessons, course_enrollments, course_enrollment_lessons, lesson_enrollments, student_answers, answer_attempts, answer_attempt_reviews и другим learning tables. User использует HTTP API Lessons для данных обучения. Это соответствует принципу, описанному в комментариях client adapters.

### 6.2 User → Lessons API

| Назначение | Endpoint и данные | Реальный вызывающий код | При недоступности |
|---|---|---|---|
| Проверить курс/урок для referral link | GET /internal/v1/catalog/courses/{courseID}/lessons/{lessonID}; возвращает IDs и title курса/урока. | lessons/referrals.go: GetPublishedLessonReferralTarget; staff_referral.go service. | Referral link не создается/не погашается; ошибка передается вызывающему. |
| Student cabinet | GET /internal/v1/lessons/students/{studentID}/cabinet. | lessons/privacy.go: StudentCabinet; internalStudentCabinet handler. | Составной cabinet endpoint отвечает 503. |
| Student progress summaries | POST /internal/v1/lessons/students/progress/summary; максимум 500 student_ids, агрегаты enrollments/activity/active course. | lessons/progress.go; staff list handler. | Список учеников не возвращает частичный progress, handler возвращает 503. |
| Privacy data export | POST /internal/v1/lessons/privacy/export; student_id. | lessons/privacy.go Export; Mini App privacy export. | Полный export не возвращается. |
| Privacy data delete | POST /internal/v1/lessons/privacy/delete; student_id. | lessons/privacy.go Delete; Mini App privacy delete. | Последующие этапы deletion не запускаются. |

Реализация клиента: [privacy.go, строки 15–45](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/clients/lessons/privacy.go#L15-L45), [progress.go, строки 12–31](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/clients/lessons/progress.go#L12-L31), [referrals.go, строки 11–36](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/clients/lessons/referrals.go#L11-L36).

### 6.3 Lessons → User API

Lessons internal UserClient вызывает:
- GET /internal/v1/users/students/{id};
- GET /internal/v1/users/students/by-telegram-id/{id};
- GET /internal/v1/users/students/{id}/learning-context;
- POST /internal/v1/users/students/{id}/curator-assignment/ensure;
- GET /internal/v1/users/curators/{staffID}/students;
- POST learning-access/validate и review-access/validate;
- POST curator-review feedback;
- GET staff dashboard identity statistics.

Контракты клиентского кода: [Lessons clients.go, строки 100–142](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/lessons/internal/clients/clients.go#L100-L142). Перечень принимаемых caller/method/path и allowlist в User: [internal_acl.go, строки 17–29](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/httpapi/internal_acl.go#L17-L29).

### 6.4 Lesson completion notification

Lessons отправляет в User POST /internal/v1/users/notifications/lesson-completed с student_id, lesson_enrollment_id и idempotency_key вида lesson-completed-{enrollmentID}. User проверяет значения и сохраняет staff event delivery для текущего куратора и активных администраторов. См. [Lessons notification_client.go, строки 10–13](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/lessons/internal/clients/notification_client.go#L10-L13), [User handlers_outbox.go, строки 325–348](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/httpapi/handlers_outbox.go#L325-L348), [staff_event_notifications.go, строки 313–349](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/repo/staff_event_notifications.go#L313-L349).

**OBSERVATION:** User сохраняет lesson_enrollment_id как ссылочный идентификатор события, а не читает строку lesson_enrollments. Реальная идемпотентность и повторная доставка между сервисами зависят от sender-side поведения, которое по самому handler полностью не устанавливается.

### 6.5 Составные операции и межсервисные риски

- Staff student list собирается из User identity/assignment records и Lessons progress response: [handlers_public.go, строки 108–119](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/httpapi/handlers_public.go#L108-L119).
- Student cabinet собирается из User profile, Lessons learning cabinet и User conversation unread count: [handlers_internal.go, строки 35–42](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/httpapi/handlers_internal.go#L35-L42).
- Privacy export объединяет User export и Lessons export; deletion выполняет Auth session revoke → Lessons learning-data delete → User personal-data delete: [handlers_public.go, строки 62–83](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/httpapi/handlers_public.go#L62-L83).

**POTENTIAL RISK:** privacy deletion — последовательная multi-service операция, не общая атомарная транзакция. Если Auth revoke прошел, а Lessons delete или User delete завершился ошибкой, система может остаться в частично удаленном состоянии. Требуется отдельный проектируемый workflow/idempotency/reconciliation policy; в рамках аудита ownership это не менялось.

## 7. Internal API и event contracts

### 7.1 User inbound contracts по caller

User различает три типа service caller с разными токенами и allowlist:

| Caller | Основные разрешенные операции |
|---|---|
| lessons | Student identity/learning context, curator assignment ensure, assigned students, learning/review authorization, curator review feedback, identity statistics, lesson-completed event ingestion. |
| lessons_bot | Telegram student registration/lookups, referral redemption, curator ensure, course mode, current curator assignment, conversations/messages/read state, interaction modes, Telegram receipts, student message delivery operations. |
| notifications_bot | Staff Telegram lookup/bind, notification preferences/history/reminder settings, notification restore, Telegram update receipts, staff event notification outbox, conversation delivery outbox. |

Подробный allowlist: [internal_acl.go, строки 12–79](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/httpapi/internal_acl.go#L12-L79). Все internal routes подключаются через RequireInternalServiceTokenRoutes: [server.go, строки 196–249](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/httpapi/server.go#L196-L249). Токены валидируются как отдельные сильные уникальные credentials: [config.go, строки 40–55](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/config/config.go#L40-L55).

### 7.2 User outbound contracts

| Caller | Receiver | Interface | Назначение / payload |
|---|---|---|---|
| User | Auth | Internal HTTP | Staff session/Mini App validation; staff provision/status/password/MFA; Mini App session revocation. |
| User | Lessons | Internal HTTP | Published catalog lookup; student cabinet/progress; privacy export/delete. |
| Lessons | User | Internal HTTP | Student identity and learning context; curator assignments/access; feedback; staff identity aggregates; lesson completion event. |
| Lessons Bot | User | Internal HTTP | Student register, referral redemption, conversation lifecycle, update receipts, student delivery outbox. |
| Notifications Bot | User | Internal HTTP | Staff Telegram linking and preferences; event/conversation delivery queue claim, authorize, complete, retry/fail. |

### 7.3 Delivery and outbox topology

В User используются две таблицы как durable queues:
- conversation_message_deliveries — доставка student/curator/admin conversation messages и reminders;
- staff_event_notification_deliveries — уведомления staff о событиях, включая student_lesson_completed.

Отдельной универсальной таблицы outbox в исследованном User SQL inventory не найдено. Bot workers не получают прямое DB ownership: они работают через claim/authorize/complete/fail endpoints. В claims применяются row locking / SKIP LOCKED и attempt counters: [conversation_delivery_claim.go, строки 23–57](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/repo/conversation_delivery_claim.go#L23-L57), [staff_event_notifications.go, строки 23–58](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/repo/staff_event_notifications.go#L23-L58), API worker routes: [handlers_outbox.go, строки 33–175 и 177–321](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/httpapi/handlers_outbox.go#L33-L175).

### 7.4 Контракты, которые требуют внимания

- User ↔ Auth: отсутствует отдельный подтвержденный контракт, которым Auth получает business role assignments без прямого чтения staff_role_assignments. Текущий контракт в auth middleware возвращает роли пользователю, но источник role state на стороне Auth — общий SQL.
- User ↔ Auth: Telegram linking и активирование staff account изменяют поля непосредственно в Auth account row; отдельный Auth-owned API для этих business profile updates в изученных User clients отсутствует.
- User ↔ Lessons: referral API передает course_id/lesson_id, User проверяет опубликованность через catalog endpoint; атомарной блокировки course/lesson publication между API call и сохранением referral не видно.
- Lessons → User: lesson-completion event имеет deterministic idempotency key, но sender retry, dead-letter и reconciliation behavior нельзя полностью доказать по User handler.
- Telegram receipts: один общий User endpoint обслуживает два bot namespaces с разными bot_key, ограниченными допустимыми значениями learning/notifications; per-caller allowlist разделяет доступ к соответствующим routes.

## 8. Transactions and RLS

### 8.1 Pools и PostgreSQL roles

Config требует:
- DATABASE_HOST, DATABASE_NAME, DATABASE_USER, DATABASE_PASSWORD;
- DATABASE_SYSTEM_USER и DATABASE_SYSTEM_PASSWORD;
- DATABASE_PASSWORD_FILE и DATABASE_SYSTEM_PASSWORD_FILE как альтернативные источники пароля;
- DATABASE_PORT, DATABASE_SSLMODE, DATABASE_MAX_CONNS, DATABASE_MIN_CONNS.
- DATABASE_USER строго равен user_runtime; DATABASE_SYSTEM_USER строго равен user_system; пароли должны отличаться.
- По умолчанию DATABASE_SSLMODE=disable, max connections 10, min 1.
- STAFF_REFERRAL_HMAC_KEY обязателен и должен декодироваться в 32 байта.

Подтверждение: [config.go, строки 61–90](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/config/config.go#L61-L90).

Database.Open создает два независимых pgx pools; system pool получает отдельные credentials и лимит соединений примерно треть общего max, runtime получает оставшиеся соединения. Startup ping и проверка role identity происходят для каждого: [postgres.go, строки 14–51](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/database/postgres.go#L14-L51).

Bootstrap role script задаёт:
- user_runtime — NOSUPERUSER NOBYPASSRLS;
- user_system — NOSUPERUSER BYPASSRLS.
Также создаются auth_runtime, lessons_runtime, lessons_system и tele_arch_migrator: [10-create-roles.sh, строки 12–30](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/deploy/postgres/init/10-create-roles.sh#L12-L30).

Проверка роли в runtime подтверждает имя current_user, rolbypassrls и rolsuper, но **не** доказывает фактические grants, наличие RLS policies или качество policy predicates: [postgres.go, строки 37–50](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/database/postgres.go#L37-L50).

### 8.2 Какие repositories используют какой pool

| Repository | Инициализация в main.go | Фактическое использование |
|---|---|---|
| StudentRepository | runtime + system через scopedPool | По умолчанию runtime; system только при withSystemAccess. |
| StaffManagementRepository | system | Все его SQL-запросы идут в user_system pool. |
| ConversationRepository | runtime + system через scopedPool | User/student scoped operations — runtime; staff/cross-student/system scope — system в отмеченных методах. |
| StaffTelegramRepository | system | Все операции включая чтение staff, link token и preferences используют system. |
| StaffEventNotificationRepository | system | Claim/authorize/sent/retry/fail/enqueue используют system. |
| ConversationDeliveryRepository | system | Claim/authorize/sent/retry/fail/cancel/defer используют system. |
| TelegramUpdateReceiptRepository | runtime | Работа с telegram_update_receipts и cleanup function использует runtime. |

Подтверждение wiring: [cmd/main.go, строки 32–43](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/cmd/main.go#L32-L43).

**Важно:** StaffManagementRepository, StaffTelegramRepository, StaffEventNotificationRepository и ConversationDeliveryRepository создаются сразу с system pool. Их SQL получает BYPASSRLS независимо от того, сопровождается ли конкретный вызов прикладной проверкой роли. Для scoped StudentRepository выбор runtime/system зависит от context marker.

### 8.3 ExecutorFromContext и nested transactions

- В исследованном User Service коде не найдено вызова ExecutorFromContext и нет общего transaction manager, который извлекает уже открытую транзакцию из context.
- scopedPool хранит Student/System scope в context, выбирает пул, открывает tx и устанавливает transaction-local RLS context. Это не ambient transaction propagation.
- QueryRow/Query/Exec scopedPool выполняют операции через собственную транзакционную обертку; методы, которым нужна атомарность между несколькими SQL statements, явно открывают pgx.Tx и передают его helper functions.
- Nested transaction abstraction/savepoint orchestration на уровне User service не обнаружено. Прямые BeginTx в методах должны оставаться локальными boundaries; передавать туда уже открытый tx через другой repository невозможно через описанный context mechanism.
- Assignment/referral/message/preferences/privacy flows используют явные pgx transactions. Cross-service operations не используют распределенную транзакцию.

Основная реализация scope: [scoped_pool.go, строки 15–97](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/repo/scoped_pool.go#L15-L97), tx wrappers: [scoped_pool.go, строки 105–149](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/repo/scoped_pool.go#L105-L149).

### 8.4 RLS context

Для student-scoped repository operations context передает studentID или TelegramID. При начале транзакции adapter устанавливает transaction-local:
- app.rls_student_id;
- app.rls_telegram_id.

Используется set_config(..., true), поэтому setting привязан к текущей транзакции и должен сбрасываться при ее завершении. Это снижает риск утечки session state при reuse pooled connection, но **не** доказывает идентичность caller.

**POTENTIAL RISK:** custom PostgreSQL GUC сам по себе не является доверенным доказательством аутентифицированного student. SQL-клиент, имеющий право выполнить запрос, может сформировать custom setting самостоятельно. В репозитории не обнаружен подписанный RLS context, серверная HMAC-проверка или защищенный механизм установки identity, который обычный runtime caller не может подделать.

Database audit формулирует то же ограничение: [database audit, строки 126–134](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/docs/database/audit.md#L126-L134).

### 8.5 System pool — операции, обходящие RLS

Любой SQL, выполненный соединением user_system, может обходить RLS, поскольку bootstrap задаёт BYPASSRLS. Вызов system pool не ограничивается одной таблицей или одной policy.

| Группа операций | Таблицы/данные | Прикладные проверки, найденные в коде |
|---|---|---|
| Staff management | staff_accounts, staff_roles, staff_role_assignments, students, assignments, audit_events | Проверка активного administrator, target account status, защита от удаления последнего administrator; отдельные role/assignment checks. |
| Curator assignment / load balancing | students, student_curator_assignments, staff_accounts, staff_role_assignments, staff_roles | Выбираются только активные сотрудники с подходящей ролью; повторная проверка кандидата в транзакции. |
| Staff Telegram linking | staff_accounts, staff_roles, staff_role_assignments, staff_telegram_link_tokens, delivery tables | Проверка linking token hash/expiry/consumed, активной учетной записи и допустимой роли, row lock. |
| Referral management | students, staff_referral_codes, staff_lesson_referral_codes, staff_accounts, staff_roles, staff_role_assignments, assignments | Проверка активного student, действительности referral/HMAC, active staff и ролей; row locks. |
| Conversation staff operations | conversations, participants, messages, reads, students, assignments, staff accounts/roles | Проверка curator/admin relationship и active assignment для операций staff. |
| Conversation delivery | conversation_message_deliveries, conversations, participants, messages, students, assignments, roles, preferences, modes, response waits | Claim lock/lease/attempt; отдельные authorization checks; per-channel predicates. |
| Staff event delivery | staff_event_notification_deliveries, staff_accounts, students, conversations, messages, reads, preferences, assignment and role tables | Claim/attempt state; authorize endpoint определяет право отправки для соответствующего recipient/event. |
| Staff audit reads/writes | staff_audit_events и generic audit_events | Доступ через staff/admin authenticated routes; generic audit insert встроен в tx с изменением бизнес-состояния. |

Операции с широким cross-student scope, например least-loaded curator lookup, staff list, administrator selection и notification recipient resolution, особенно зависят от корректности application-level predicates.

### 8.6 Search path и public

- В текущем openPool pgx config не задает search_path.
- Большая часть SQL ссылается на таблицы по неуточненному имени.
- Некоторые User SQL явно используют public.* (в частности telegram_update_receipts, staff_event_notification_deliveries и отдельные joins).
- database audit также предупреждает, что переход в схемы auth/user/lessons без review всех неуточненных и public-qualified запросов сломает совместимость: [database audit, строки 138–142](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/docs/database/audit.md#L138-L142).

**POTENTIAL RISK:** без явного schema qualification/контролируемого search_path результат разрешения неуточненных table names зависит от session configuration и grants. Проверить реальный search_path можно только на развернутом DB соединении.

## 9. Security concerns

### Подтвержденные особенности

1. **BYPASSRLS системная роль:** user_system имеет BYPASSRLS и используется значительной частью repository layer. Роль NOSUPERUSER, но RLS не является барьером для этого пула.
2. **Неподписанный GUC context:** app.rls_student_id / app.rls_telegram_id устанавливаются как custom GUC; серверная проверка подписанного контекста в исходном дереве не найдена.
3. **Split-write Auth account row:** User меняет account_status при activation и telegram fields при linking в staff_accounts, которую Auth считает своей account table.
4. **Shared authorization source:** User пишет role assignments, Auth читает их при authentication/session handling. Поломка consistency или grants имеет влияние на security decisions Auth.
5. **Shared generic audit deletion:** User privacy deletion удаляет audit_events для student entity. Эта таблица также используется Auth и Lessons; ownership и retention semantics не определены. Возможен побочный эффект для audit trail другого сервиса, если там есть student-scoped audit rows.
6. **Неизвестный DB function security:** runtime role вызывает public.prune_telegram_update_receipts(); function body и ее SECURITY DEFINER/search_path/grants отсутствуют в источниках аудита.
7. **Не подтверждены actual policies/grants:** в ветке нет domain migration SQL для объектов User и RLS policies. Bootstrap создает role identities, но сам по себе не доказывает least-privilege table grants.
8. **Unqualified relation names:** schema resolution не закреплен в pgx startup config.
9. **Distributed privacy deletion:** Auth revoke, Lessons delete и User delete — отдельные запросы к разным сервисам без общей транзакции/компенсации.
10. **Readiness неполон относительно dependencies:** User main readiness ping-ит оба DB pools и Auth readiness, но не Lessons readiness. При этом cabinet, progress, referral, privacy flows требуют Lessons. Сбой Lessons может не перевести User в not-ready.

### Защитные проверки, которые следует подтвердить перед будущим DDL

- PostgreSQL tests на grants и policies для user_runtime и user_system отдельно.
- Проверка, что runtime не может прочитать/изменить чужие student rows без доверенного signed context; тесты должны пытаться самостоятельно менять custom GUC.
- Проверка, что user_system имеет только минимальные необходимые schema/table/function privileges, несмотря на BYPASSRLS.
- Явный перечень разрешенных system-pool операций и отдельные integration tests для каждой операции.
- Проверка body и security properties prune_telegram_update_receipts.
- Проверка отсутствия возможности shadowing объектов через search_path; фиксированный search_path или полная qualification после схемного решения.
- Разделение staff account lifecycle fields и User-owned business profile updates.
- Определение retention/deletion policy для shared audit_events, чтобы User deletion не удалял чужие security audit rows.
- Contract tests на service-specific internal tokens и allowlist для каждого caller.
- Reconciliation strategy для частично выполненной privacy deletion.

Наличие проверки роли в приложении не заменяет table grants и database policies. Database audit ранее отдельно отмечает, что role identity check проверяет имя и bypass flags, но не grants/policy expressions: [database audit, строки 126–134](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/docs/database/audit.md#L126-L134).

## 10. Архитектурные конфликты

### 10.1 Auth/User — staff_accounts

Физическая таблица содержит и Auth account fields, и User business/profile/linking fields. Auth вставляет и обновляет security credentials/status, User обновляет статус при активации и Telegram ID. В результате ownership одной row разделен между двумя сервисами. Это наиболее значимый конфликт после generic audit_events.

### 10.2 Auth/User — staff authorization

User является writer для staff_role_assignments, Auth потребляет данные при создании/проверке auth identity. Без узкого authorization contract прямое DB read связывает Auth со схемой User и делает миграцию роли чувствительной к миграции Auth.

### 10.3 Auth/User/Lessons — audit_events

Общее имя generic audit_events используется всеми тремя сервисами. User INSERT/DELETE, Auth INSERT/SELECT, Lessons audit write. Удаление student-scoped записей User может затронуть строки, смысл и retention которых определял Auth или Lessons.

### 10.4 User/Lessons — student/learning records

Граница в целом проходит через HTTP: User owns identity/assignment, Lessons owns course/lesson/progress/answers. Course/lesson identifiers хранятся User в referral table, но catalog truth запрашивается у Lessons. Здесь прямой DB access conflict в изученном коде не обнаружен.

### 10.5 User/Bots — notification delivery

Delivery state в User, а работающие Telegram bot processes обращаются по caller-scoped API. Этот подход согласованнее прямого доступа к общей таблице. Нужно сохранить API boundary при последующих разделениях базы.

### 10.6 RLS vs system pool

Часть student-context операций использует runtime GUC, а системные/межстуденческие операции используют BYPASSRLS pool. Поведение должно быть описано как явное привилегированное service operation, а не как обычный RLS-scoped repository access.

### 10.7 README / implementation drift

README утверждает, что User не запрашивает Auth DB, и описывает DATABASE_USER=bible_runtime, в то время как текущая конфигурация требует user_runtime/user_system и фактический код напрямую работает с Auth tables: [User README, строки 5–11 и 127–129](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/README.md#L5-L11), [config.go, строки 61–74](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/config/config.go#L61-L74). В комментариях scoped_pool также остались старые bible_runtime/bible_system названия: [scoped_pool.go, строки 45–79](https://github.com/Quantum103/Tele_arch/blob/dcfe8ea99aa36eaaa46e97fda21734268d293ce1/user-service/internal/repo/scoped_pool.go#L45-L79).

## 11. Рекомендации по будущему разделению данных

Это рекомендации для отдельного архитектурного этапа, а не решения о финальном владельце shared tables.

1. **Разделить staff authentication account и business profile.** Auth должен оставаться владельцем credential/session/MFA/account-security fields. User profile и Telegram linking fields следует представлять отдельной User-owned моделью, связанной стабильным Auth-issued staff ID. Нужен контракт синхронизации, а не запись User в Auth account row.
2. **Зафиксировать ownership staff roles.** Сейчас User writes, Auth reads. Следует выбрать владельца business roles и определить read contract/snapshot для Auth. До этого не менять физическую схему role tables.
3. **Отделить или формализовать audit streams.** staff_audit_events уже User-specific; generic audit_events нужно либо явно определить как платформенный append-only API с отдельным владельцем/retention policy, либо разделить на service-owned audit records. Удаление audit rows из student privacy workflow требует отдельной согласованной политики.
4. **Сохранить контрактную границу User–Lessons.** Student identity и assignment должны приходить через User contract; course/lesson/progress data — через Lessons contract. Не переносить в User SQL joins к learning tables.
5. **Оформить lesson completion как устойчивый event contract.** Зафиксировать schema/version, idempotency semantics, sender retry и receiver reconciliation. User должен подтверждать принятие события, но не превращаться в источник факта завершения урока.
6. **Явно каталогизировать system-pool use cases.** Для каждой операции записать таблицы, CRUD, actor check, reason for bypass, допустимый caller и test case. Где возможно, перейти на runtime scope или узкие DB views/procedures после безопасной реализации policies.
7. **Подписать student RLS context.** Не считать client-supplied custom GUC доказательством identity. Нужен защищенный механизм, проверяемый внутри БД, и integration tests, подтверждающие невозможность spoofing.
8. **Определить схему/search_path до физического перемещения таблиц.** В текущем SQL много unqualified references и есть explicit public.* references; перенос схемы должен сопровождаться миграцией и полным поиском обращений.
9. **Сделать privacy deletion управляемой saga.** Добавить устойчивое состояние удаления, idempotent commands, retry/reconciliation и доказуемое завершение в Auth, Lessons и User. Не пытаться решать это одной локальной транзакцией.
10. **Сохранить User API для bot workers.** Не выдавать bots DB credentials; delivery queue и Telegram update receipts остаются за User API даже если физическая база будет разделена.

## 12. Открытые вопросы

1. Какая реальная развернутая схема у каждой из 20 таблиц и существуют ли legacy объекты вне миграционного каталога?
2. Какие реальные grants выданы user_runtime и user_system на каждую таблицу, sequence и функцию?
3. Какие RLS policies созданы в production, включены ли FORCE ROW LEVEL SECURITY и соответствуют ли они текущим SQL?
4. Как защищается подписанный контекст в текущей среде, если он вводился вне исследуемого repository snapshot? В исходном коде verifier не обнаружен.
5. Каково точное тело public.prune_telegram_update_receipts(), его SECURITY DEFINER mode, owner, search_path и execute grants?
6. Должен ли User активировать Auth account, или activation должна стать Auth-owned API operation с role assignment event/contract?
7. Кто является конечным владельцем staff_roles/staff_role_assignments и как Auth получает актуальные role claims без прямого чтения DB?
8. Какова retention/deletion policy generic audit_events? Допустимо ли удаление User всех student entity audit rows, включая созданные Auth/Lessons?
9. Должны ли staff Telegram ID/username оставаться в Auth account record либо перейти в User staff profile?
10. Каким образом Lessons повторяет lesson-completed event при временной недоступности User? Где находится sender-side retry/dead-letter evidence?
11. Как обрабатывается частичная privacy deletion после успешного Auth revoke и неуспешного Lessons/User delete?
12. Должен ли User readiness включать Lessons readiness или зависимость проверяется на уровне отдельных endpoint health?
13. Есть ли в live DB отдельные schema/search_path settings, которые не отражены в текущем pgx pool config?
14. Какая exact column/constraint/index definition установлена для 20 таблиц? Текущий аудит анализирует код SQL, а не фактическую catalog metadata.

---

## Приложение A. Основные проверенные пакеты

**User Service**
- cmd/main.go;
- internal/config;
- internal/database;
- internal/repo — все SQL repositories, включая scoped_pool и все conversation/delivery/staff/student repositories;
- internal/service — students, staff_management, staff_referral, staff_telegram, conversations и conversation subservices;
- internal/clients/auth и internal/clients/lessons;
- internal/httpapi — server, internal ACL, staff/student handlers, outbox, Telegram receipt handlers, request audit;
- internal/middleware;
- internal/models.

**Auth Service**
- internal/repo/staff_auth.go;
- internal/repo/staff_admin.go;
- internal/service/staff_admin.go;
- internal/config;
- credential, session, MFA, role lookup and audit query paths.

**Lessons Service**
- internal/clients/clients.go;
- internal/clients/notification_client.go;
- internal/clients/cabinet.go;
- internal/handlers/internal_student_privacy.go;
- internal/handlers/internal_student_cabinet.go;
- internal/handlers/internal_student_progress.go;
- internal/handlers/catalog_handlers.go;
- internal/repo/student_privacy.go;
- internal/repo/student_cabinet.go;
- internal/repo/student_progress_summaries.go.

**Database/runtime evidence**
- user-service/internal/config/config.go;
- user-service/internal/database/postgres.go;
- user-service/internal/repo/scoped_pool.go;
- deploy/postgres/init/10-create-roles.sh;
- docker-compose.yml;
- docs/database/audit.md;
- docs/database/erd.md.

## Приложение B. Границы доказательности

- Это статический repository audit на одном неизменяемом commit, а не live database inspection.
- Указанные SQL operations подтверждают намерения и фактические пути приложения, но не доказывают, что таблицы/колонки существуют в развернутой БД.
- Неуточненная schema не превращена в утверждение public; физическое schema placement нужно сверить с PostgreSQL catalog.
- Не делались изменения application code, SQL migrations, roles, grants, schema, Compose, API или других документов.
- Ни одна общая таблица не получила окончательного архитектурного владельца по итогам этого аудита.
