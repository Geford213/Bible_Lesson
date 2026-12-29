# PostgreSQL ownership model and service contracts

**Статус:** целевая архитектура для последующей реализации.  
**Базовая ветка:** `integration/postgresql-foundation`  
**Базовый commit:** `dcfe8ea99aa36eaaa46e97fda21734268d293ce1`  
**Рабочая ветка:** `architecture/postgresql-ownership-model`  
**Область:** Auth Service, User Service, Lessons Service и Platform database infrastructure.  
**Ограничение:** документ не создаёт DDL, миграции, роли, grants, RLS policies, endpoints или изменения приложения.

## 0. Итоговое архитектурное решение

Целевая модель — **одна PostgreSQL database `tele_arch`, четыре закрытые схемы-владельца (`auth`, `user`, `lessons`, `platform`) и отдельная `public` только для текущей истории Migration Engine и совместимых инфраструктурных объектов**. Приложения работают только через собственную схему и внутренние HTTP/event contracts. Общие database credentials и прямой SQL-доступ между bounded contexts не допускаются.

Единственный источник истины для каждой области:

| Область | Владелец | Источник истины |
|---|---|---|
| Staff authentication | Auth | Credentials, auth status, MFA, sessions, recovery и device rotation |
| Staff authorization | Auth | Staff role catalogue, role assignments, permissions и effective authorization revision |
| Staff business profile | User | Display name, staff business status, Telegram profile/linking и рабочие атрибуты |
| Student identity | User | Student profile, Telegram identity, account status и student settings |
| Curator assignment | User | Текущее и историческое назначение студента куратору |
| Referrals | User | Referral tokens, HMAC и attribution |
| Conversations and delivery | User | Conversations, messages, read state, response waits и durable notification/delivery state |
| Learning and educational content | Lessons | Catalog, lessons/versions, enrollment, progress, answers, attempts, reviews, Bible cache and publishing jobs |
| Central audit ledger | Platform | Append-only audit projection |
| Migration history | Platform DB infrastructure | Текущая global migration history, управляемая Migration Engine |

**Решения по двум главным конфликтам:**

1. Текущая `staff_accounts` — смешанная физическая запись. Она разделяется: Auth получает `auth.staff_auth_accounts`, User получает `user.staff_profiles`. Login email и security state остаются в Auth; display name, Telegram и business attributes переходят в User.
2. `staff_roles` и `staff_role_assignments` относятся к authorization, а не к staff business profile. Их единственный владелец — Auth. User больше не читает и не изменяет эти таблицы напрямую: управление ролями и получение актуальных claims выполняются через Auth contracts. User-owned `student_curator_assignments` остаётся отдельной бизнес-сущностью и не переносится в Auth.

Общая `audit_events` становится Platform-owned append-only ledger. Для атомарности с локальной бизнес-транзакцией каждый сервис сначала пишет собственный audit outbox; Platform принимает события идемпотентно и строит центральную проекцию.

---

## 1. Проверенное исходное состояние

### 1.1. Базовая ветка и C0

На момент проверки HEAD `integration/postgresql-foundation` равен:

`dcfe8ea99aa36eaaa46e97fda21734268d293ce1`

C0 присутствует в этой ветке. Проверены дерево репозитория и следующие реальные артефакты:

- `db/migrate/postgres/`: Runner, history, lock, execution, SQL safety и PostgreSQL integration tests;
- `db/migrations/.gitkeep`: доменные миграции пока отсутствуют;
- `docs/database/migrations.md` и `docs/database/postgresql-bootstrap.md`;
- `deploy/postgres/init/10-create-roles.sh`;
- `deploy/db-secrets/init-secrets.sh`;
- `docker-compose.yml`;
- Auth, User и Lessons database configuration / pool setup.

Подтверждённые факты C0:

- Compose создаёт одну database `tele_arch` на одном PostgreSQL server. Все три runtime DSN используют эту же database.
- Bootstrap создаёт роли `auth_runtime`, `user_runtime`, `user_system`, `lessons_runtime`, `lessons_system`, `tele_arch_migrator`.
- `auth_runtime`, `user_runtime`, `lessons_runtime`, `tele_arch_migrator` создаются как `NOSUPERUSER NOBYPASSRLS`. У `user_system` и `lessons_system` сейчас `BYPASSRLS`.
- Runtime table grants и доменные таблицы в C0 не создаются. Это инфраструктурный bootstrap, а не готовая доменная БД.
- `public` получает запрет `CREATE` для `PUBLIC`; мигратор получает `CONNECT, CREATE` на database и `USAGE, CREATE` на `public`.
- Migration CLI не стартует автоматически вместе с приложениями и не является обязательной Compose dependency.
- Runner использует отдельный pgx connection, проверяет `current_user`, `session_user`, `current_database()`, `rolsuper`, `rolbypassrls`; ожидает прямое подключение как `tele_arch_migrator` к `tele_arch`.
- История `public.tele_arch_schema_migrations` принадлежит migrator и защищена проверками структуры, owner, constraints, RLS, triggers и rewrite rules.
- Миграции — прямые SQL-файлы в одном каталоге `db/migrations/`, формат имени `NNNNNN_lowercase_snake_case_name.up.sql`. Версия — шесть десятичных цифр, уникальная, больше нуля. Checksum — SHA-256 точных байтов файла.
- Каждая migration применяется в отдельной транзакции; history insert входит в ту же транзакцию. Один session advisory lock защищает весь проход.
- Runner не поддерживает destructive down-команду и запрещает SQL, несовместимый с транзакционным применением, включая `CREATE INDEX CONCURRENTLY`.
- `db/migrations/` в проверенном commit содержит только placeholder. Domain DDL, таблицы, policies и app grants в этом снимке отсутствуют.

### 1.2. Три аудита и точные версии

Все три PR открыты, не слиты, направлены в `integration/postgresql-foundation`, основаны на том же проверенном commit.

| Аудит | PR | Head branch | Проверенный head SHA | Документ |
|---|---:|---|---|---|
| Auth | [#20](https://github.com/Quantum103/Tele_arch/pull/20) | `audit/database-auth-ownership` | `376bbe36a8f66c516cd32abbebc07bd90e0e18e8` | `docs/database/ownership/auth-data-access.md` |
| Lessons | [#21](https://github.com/Quantum103/Tele_arch/pull/21) | `audit/database-lessons-ownership` | `dffb6b78f9017a61004a48a183f4bffea62b59af` | `docs/database/ownership/lessons-data-access.md` |
| User | [#22](https://github.com/Quantum103/Tele_arch/pull/22) | `audit/database-user-ownership` | `89eb1e45e689b108cf8d8552f7496466aaefdf46` | `docs/database/ownership/user-data-access.md` |

Документы прочитаны непосредственно из указанных head branches, а не только по PR descriptions. Все три аудита исследовали source snapshot `dcfe8ea99aa36eaaa46e97fda21734268d293ce1`.

### 1.3. Достоверность и ограничения доказательств

**Подтверждено исходным кодом:** relation names в SQL, операции SELECT/INSERT/UPDATE/DELETE, repository wiring, pools, HTTP clients/handlers, caller allowlists и локальные transaction boundaries.

**Не подтверждено:** реальная schema placement в работающей БД, физическое существование таблиц, владельцы объектов, реальные grants, constraints/indexes, RLS enable/force/policies, triggers и deployed search_path. Ни один аудит не имел live catalog access; domain migrations в базовом commit отсутствуют.

Следовательно, далее «текущая таблица» означает SQL relation reference в репозитории. Запись `public.table` в отчётах — ожидаемое разрешение имени при стандартном search_path, а не доказанная физическая схема.

---

## 2. Метод сводного реестра

CRUD обозначения:

- **R** — SELECT;
- **I** — INSERT;
- **U** — UPDATE/UPSERT;
- **D** — DELETE.

Количество прямых table references из трёх отчётов:

| Источник | Уникальных relation names в отчёте |
|---|---:|
| Auth | 8 |
| User | 20 |
| Lessons | 23 |
| Всего упоминаний | 51 |
| Повторные упоминания | 5 |
| **Уникальных таблиц** | **46** |

Из 51 упоминания исключены только дубли: `staff_accounts`, `staff_roles`, `staff_role_assignments` встречаются и в Auth, и в User; `audit_events` встречается во всех трёх сервисах. Поэтому общий inventory — **46**, а не 51.

В каждой строке ниже указаны фактические SQL-операции из аудитов. «API» означает, что сервис обращается к данным через HTTP contract, а не имеет прямого SQL доступа.

---

## 3. Unified table inventory

### 3.1. Shared staff relations, Auth relations и audit

| Таблица | Текущие SQL readers | Текущие SQL writers / операции | Целевой владелец и namespace | Целевой доступ и disposition |
|---|---|---|---|---|
| `staff_accounts` | Auth R; User R | Auth I/U; User U | **Разделить:** Auth → `auth.staff_auth_accounts`; User → `user.staff_profiles` | Старую смешанную relation временно удерживает Auth как legacy source только на время cutover. User прекращает прямой SQL. После backfill legacy relation удаляется. |
| `staff_roles` | Auth R; User R | Каталог в исследованных repositories не изменяется | **Auth** → `auth.staff_roles` | User получает role catalogue и claims через Auth API / versioned projection; прямой SQL запрещён. |
| `staff_role_assignments` | Auth R; User R | User I/U; Auth читает активные назначения | **Auth** → `auth.staff_role_assignments` | Grant/revoke — только Auth API. User-owned student-to-curator assignment не является этой таблицей и остаётся в User. |
| `staff_sessions` | Auth R | Auth I/U | **Auth** → `auth.staff_sessions` | Только Auth; другие сервисы валидируют session через Auth API. |
| `staff_mfa_challenges` | Auth R | Auth I/U/D | **Auth** → `auth.staff_mfa_challenges` | Только Auth; challenge digest, attempts, expiry, consumed state и auth_version не выдаются другим сервисам. |
| `staff_mfa_recovery_codes` | Auth R | Auth I/D | **Auth** → `auth.staff_mfa_recovery_codes` | Только Auth; хранятся хеши, не plaintext recovery codes. |
| `staff_mfa_device_rotations` | Auth R | Auth I/U | **Auth** → `auth.staff_mfa_device_rotations` | Только Auth; ciphertext pending TOTP material доступен только Auth. |
| `audit_events` | Auth R; User SELECT не найден; Lessons SELECT не найден | Auth I; User I/D; Lessons I | **Platform** → `platform.audit_events` | Центральная таблица append-only. Сервисы больше не пишут/удаляют строки напрямую; запись через локальный outbox и Platform ingestion. |

### 3.2. User Service relations

| Таблица | Текущий SQL reader / writer | Фактические операции | Целевой владелец / namespace | Разрешённый внешний доступ |
|---|---|---|---|---|
| `students` | User | R/I/U/D | **User** → `user.students` | Lessons получает student projection и status через User API; bots — через User API. |
| `student_curator_assignments` | User | R/I/U/D | **User** → `user.student_curator_assignments` | Lessons получает current curator и authorization decision через User API; Auth не читает таблицу. |
| `staff_referral_codes` | User | R/I/U | **User** → `user.staff_referral_codes` | Referral redemption только через User API; raw code/HMAC не передаётся Lessons. |
| `staff_lesson_referral_codes` | User | R/I | **User** → `user.staff_lesson_referral_codes` | Lessons подтверждает published course/lesson через catalog API; referral ownership остаётся User. |
| `staff_telegram_link_tokens` | User | R/I/U/D | **User** → `user.staff_telegram_link_tokens` | Telegram linking только через User API; хранится token hash, не plaintext token. |
| `staff_notification_preferences` | User | R/I/U | **User** → `user.staff_notification_preferences` | Notifications Bot получает/меняет preferences через caller-scoped User API. |
| `staff_event_notification_deliveries` | User | R/I/U/D | **User** → `user.staff_event_notification_deliveries` | Lessons отправляет completion event через User API; Notifications Bot claim/authorize/complete/retry через User API. Прямой SQL ботам запрещён. |
| `staff_audit_events` | User | R/I | **User** → `user.staff_audit_events` | Отдельный User-owned HTTP/request audit. Не является синонимом центрального `platform.audit_events`. Runtime не удаляет записи. |
| `conversations` | User | R/I/U/D | **User** → `user.conversations` | Lessons и bots используют внутренние conversation contracts. |
| `conversation_participants` | User | R/I/U/D | **User** → `user.conversation_participants` | Внешние сервисы получают membership только через User API. |
| `conversation_messages` | User | R/I/D | **User** → `user.conversation_messages` | Сообщения создаются/читаются через User API; изменение уже созданного payload не предоставляется общим runtime grants. |
| `conversation_message_reads` | User | R/I/D | **User** → `user.conversation_message_reads` | Read state только через User API. |
| `conversation_message_deliveries` | User | R/I/U/D | **User** → `user.conversation_message_deliveries` | Worker endpoints User; bots не подключаются к PostgreSQL. |
| `conversation_response_waits` | User | R/I/U/D | **User** → `user.conversation_response_waits` | Управление reminders/response wait через User API и User-owned workers. |
| `student_chat_modes` | User | R/I/U/D | **User** → `user.student_chat_modes` | Только User API. |
| `telegram_update_receipts` | User | R/I/U; cleanup через DB function | **User** → `user.telegram_update_receipts` | Два bot namespaces используют User API; cleanup — узкая DB function, не произвольное право DELETE. |

**Новые User-owned relations, не входящие в исходные 46:**

- `user.staff_profiles` — новая бизнес-профильная таблица вместо User-полей в `staff_accounts`.
- `user.staff_authorization_projection` — необязательная read projection Auth roles/status для фильтрации и staff dashboards. Это не источник истины и не разрешение на выдачу прав; projection обновляется только по Auth events.
- `user.audit_outbox` — локальная очередь доставки audit events в Platform.

### 3.3. Lessons Service relations

| Таблица | Текущий SQL reader / writer | Фактические операции | Целевой владелец / namespace | Разрешённый внешний доступ |
|---|---|---|---|---|
| `course_categories` | Lessons | R/I | **Lessons** → `lessons.course_categories` | Public published catalog — read API; authoring — Lessons staff API. |
| `courses` | Lessons | R/I/U | **Lessons** → `lessons.courses` | Catalog/referral metadata через Lessons API; внешняя запись запрещена. |
| `course_lessons` | Lessons | R/I | **Lessons** → `lessons.course_lessons` | Только Lessons catalog/authoring/learning API. |
| `lessons` | Lessons | R/I | **Lessons** → `lessons.lessons` | Только Lessons API. |
| `lesson_versions` | Lessons | R/I/U | **Lessons** → `lessons.lesson_versions` | Published versions неизменяемы для обычного runtime; новые изменения только через draft/revision/publish workflow. |
| `lesson_questions` | Lessons | R/I/U | **Lessons** → `lessons.lesson_questions` | Только Lessons; корректность/expected answer доступны только разрешённым staff/review flows. |
| `question_options` | Lessons | R/I/D | **Lessons** → `lessons.question_options` | Только Lessons authoring/learning APIs. |
| `question_criteria` | Lessons | R/I/D | **Lessons** → `lessons.question_criteria` | Только Lessons authoring/evaluation. |
| `question_common_mistakes` | Lessons | R/I/D | **Lessons** → `lessons.question_common_mistakes` | Только Lessons authoring/evaluation. |
| `bible_passages` | Lessons | R/I/D* | **Lessons** → `lessons.bible_passages` | Curricular references; external Bible providers не получают DB credentials. |
| `question_bible_passages` | Lessons | R/I/D | **Lessons** → `lessons.question_bible_passages` | Только Lessons authoring. |
| `course_enrollments` | Lessons | R/I/U/D* | **Lessons** → `lessons.course_enrollments` | Student ID и curator ID — opaque external identifiers; User получает status/projection только через API. |
| `course_enrollment_lessons` | Lessons | R/I/D* | **Lessons** → `lessons.course_enrollment_lessons` | Pinned course-run snapshot доступен только Lessons APIs. |
| `lesson_enrollments` | Lessons | R/I/U/D* | **Lessons** → `lessons.lesson_enrollments` | Student progress через Lessons API; User не меняет enrollment SQL. |
| `student_answers` | Lessons | R/I/U/D* | **Lessons** → `lessons.student_answers` | Только student-scoped Lessons API и разрешённые review/export flows. |
| `student_answer_options` | Lessons | R/I/D | **Lessons** → `lessons.student_answer_options` | Только Lessons. |
| `answer_attempts` | Lessons | R/I/U/D* | **Lessons** → `lessons.answer_attempts` | Submitted snapshot защищён от изменения; processing metadata меняется только processing workflow. |
| `answer_attempt_options` | Lessons | R/I/D | **Lessons** → `lessons.answer_attempt_options` | Только Lessons. |
| `answer_attempt_reviews` | Lessons | R/I/D* | **Lessons** → `lessons.answer_attempt_reviews` | Review decision пишет только Lessons; User предоставляет identity/authorization, но не владеет решением. |
| `bible_chapters` | Lessons | R/I/U | **Lessons** → `lessons.bible_chapters` | Lessons cache; внешние источники текста не имеют DB access. |
| `bible_chapter_telegraph_links` | Lessons | R/I | **Lessons** → `lessons.bible_chapter_telegraph_links` | Ссылка читается через Lessons/Bot API. |
| `bible_chapter_telegraph_jobs` | Lessons | R/I/U | **Lessons** → `lessons.bible_chapter_telegraph_jobs` | Claim/lease/complete/retry — только Lessons-owned worker или узкий worker API. |

* DELETE обнаружен только для privacy cleanup либо orphan cleanup, а не как обычная бизнес-операция. Для `bible_passages` удаляются orphaned rows после отвязки от draft question. В `audit_events` Lessons делает INSERT, но не обнаружено SELECT/UPDATE/DELETE.

### 3.4. Сводка целевого владения

Итого 46 legacy relation names классифицированы без неопределённого «shared table»:

- **Auth:** 4 только Auth relation names плюс Auth ownership для staff authentication/authorization после разделения `staff_accounts` и переноса двух role relations; целевые таблицы описаны в разделе 4.
- **User:** 16 собственных User relation names плюс новая `user.staff_profiles`; role catalogue и role assignments не принадлежат User.
- **Lessons:** 22 Lessons relation names.
- **Platform:** одна `audit_events` relation, централизованная как `platform.audit_events`.
- Старую `staff_accounts` не сохранять как конечную общую relation: на переходе физический owner один — Auth; итоговая модель — две отдельные owner tables.

В каждой целевой таблице ровно один owner schema/role. Ни один service runtime не получает прямой write grant в schema другого сервиса.

---

## 4. Auth / User staff identity и authorization model

### 4.1. Разделение полей

Текущая `staff_accounts` содержит несколько понятий, которые должны перестать делить физическую запись.

| Текущее поле / смысл | Целевой owner | Целевая структура | Причина |
|---|---|---|---|
| `id` / stable staff identity | Auth выдаёт ID; User хранит opaque reference | `auth.staff_auth_accounts.staff_id` и `user.staff_profiles.staff_id` | Один стабильный ID связывает сервисные модели без cross-schema FK. |
| `email` | Auth | `auth.staff_auth_accounts.login_email` | Login principal/unique identity; другие сервисы получают только разрешённую projection. |
| `password_hash` | Auth | `auth.staff_auth_accounts.password_hash` | Credential secret. |
| `account_status` | Auth | `auth.staff_auth_accounts.auth_status` | Влияет на login, sessions и auth_version; менять может только Auth. |
| `must_change_password` | Auth | `auth.staff_auth_accounts.must_change_password` | Authentication lifecycle. |
| `auth_version` | Auth | `auth.staff_auth_accounts.auth_version` | Инвалидация challenge/session expectations. |
| `mfa_enabled`, `mfa_secret_ciphertext`, `mfa_last_counter`, `mfa_enabled_at`, `mfa_recovery_codes_rotated_at`, `mfa_challenge_last_issued_at` | Auth | Auth account/MFA relations | MFA и credential security state. |
| `display_name` | User | `user.staff_profiles.display_name` | Бизнес-профиль, не credential. |
| `telegram_id`, `telegram_username` | User | `user.staff_profiles.telegram_id/telegram_username` | Business Telegram linking and contact projection; linking tokens также User-owned. |
| Business preferences/labels/settings | User | `user.staff_profiles` и существующие User preference tables | Настройки работы и профиля. |
| `staff_roles` / `staff_role_assignments` | Auth | `auth.staff_roles`, `auth.staff_role_assignments` | Authorization roles/assignments — не staff profile и не student curator assignment. |

Login email не дублируется в User как второй источник истины. User получает разрешённый email projection через Auth API только там, где он нужен для staff directory/operations. Display name и Telegram данные Auth не владеет и не изменяет.

### 4.2. Authentication, business profile и authorization — три разные модели

**Authentication (Auth):** password hash, login identifier, account authentication status, MFA, sessions, recovery codes, challenges, security counters and authentication events.

**Staff business profile (User):** display name, employment/business state, Telegram profile, work settings and staff-facing business metadata.

**Authorization (Auth):** role catalogue, assignments, permission definitions, role-permission mappings, effective permission evaluation, authz revision and session role projection.

**Student-to-curator assignment (User):** связь конкретного student с конкретным curator, assignment history, assignment transfer and related conversations. Она не является staff role assignment.

Business status и authentication status не сливаются в одно поле:
- User business profile может быть `pending`, `active`, `suspended` или `terminated`;
- Auth authentication state — `inactive` / `active` / `disabled` по согласованному lifecycle;
- разрешение сотруднику выполнять business action требует актуального Auth authorization и подходящего User business profile;
- возможность войти в систему контролирует Auth. User не обновляет Auth status SQL.

### 4.3. Владение staff roles

**Проблема:** сейчас User является writer для role assignments, а Auth читает те же записи для session role projection и administrator checks. User также напрямую обращается к staff account/role relations в многочисленных repositories.

**Рассмотренные варианты:**
1. Оставить role tables в User, а Auth читать User SQL/API.
2. Назначить роль-таблицы Auth, потому что они являются security authorization state, непосредственно используемым Auth при login/session/admin checks.
3. Создать новый самостоятельный IAM microservice.

**Выбрано:** вариант 2. Auth владеет staff role catalogue, role assignments и permissions. Новый отдельный IAM service не вводится на этом этапе.

**Причины:** исключается split-write и cross-service SQL; Auth может атомарно обновить роли, authorization revision и собственные security/session side effects; User остаётся владельцем бизнес-профиля и student-to-curator relationships. User управляет staff roles через Auth internal API и использует Auth session projection / versioned authorization read contract.

**Последствия:**
- Auth добавляет внутренние операции grant/revoke/list/effective permissions (это будущие API, не создаются этим PR).
- User удаляет SQL joins к `staff_roles` и `staff_role_assignments`; фильтрация staff/curator lists получает Auth authorization projection.
- Auth role changes генерируют versioned `StaffAuthorizationChanged` event. User может поддерживать `user.staff_authorization_projection` как read model, но не изменяет authoritative roles.
- Для чувствительных решений stale projection не принимается: нужен актуальный Auth decision/snapshot или отказ. Cache допустим для отображения и некритичных списков, но не как источник окончательного allow/deny.
- Учётная запись не должна становиться Auth-active до завершения безопасного provisioning и назначения хотя бы одной разрешённой роли.

### 4.4. Staff provisioning saga

Текущая рабочая последовательность подтверждена кодом: User вызывает Auth provision, Auth создаёт inactive credential account; User затем в своей транзакции создаёт первую role assignment и активирует Auth account прямым SQL. Последняя часть нарушает ownership.

Целевая последовательность:

1. User запрашивает Auth provision. Auth создаёт inactive account и возвращает stable staff ID и temporary credential один раз.
2. User в локальной транзакции создаёт `user.staff_profiles` со статусом `pending`, business attributes и локальную запись provisioning workflow/outbox.
3. User вызывает Auth role-assignment API с idempotency key; Auth записывает role assignment и повышает authz revision.
4. Только после успешного role assignment User инициирует Auth account activation через текущий status contract либо расширенный provisioning-completion contract. Auth проверяет наличие допустимой роли и меняет auth status в собственной транзакции.
5. User переводит business profile в `active` после успешного подтверждения. При временной недоступности Auth профиль остаётся `pending`, account — неактивным; retry/reconciliation идёт по operation ID.
6. Повторный запрос с тем же idempotency key возвращает тот же результат. Никакой сервис не пишет чужую таблицу, временный пароль не логируется.

Это saga, а не distributed transaction. Сбой после шага 2 оставляет безопасный pending profile/account; он подлежит reconciliation/expiry policy.

### 4.5. Прямые SQL-зависимости, которые необходимо убрать

- User direct SELECT/UPDATE `staff_accounts` для directory, Telegram linking, account lifecycle и staff selection.
- User direct SELECT `staff_roles` и `staff_role_assignments` для staff/admin/curator authorization.
- User direct INSERT/UPDATE `staff_role_assignments` при grant/revoke/activation.
- Auth direct SELECT `staff_roles` / `staff_role_assignments` заменять не требуется после переноса этих relations в Auth schema: это станет owner-local SQL.
- Auth больше не возвращает User-owned display name/Telegram profile из собственных credential rows; эти поля берутся через User profile API/read projection.
- Lessons не имеет прямого SQL доступа к staff/User tables уже сейчас; это правило сохраняется.

---

## 5. Audit architecture

### 5.1. Выбранная модель: local transactional outbox + Platform append-only ledger

**Проблема:** `audit_events` напрямую пишется тремя сервисами. Auth читает события для MFA-reset cooldown. User удаляет student audit rows при privacy deletion. Поэтому текущая таблица одновременно security log, business audit и cross-service mutable store.

**Рассмотренные варианты:**
1. Сохранить одну общую таблицу и выдать всем runtime INSERT/SELECT/DELETE.
2. Оставить только отдельные audit tables каждого сервиса.
3. Комбинировать локальный transactional outbox с центральной Platform append-only проекцией.

**Выбрано:** вариант 3.

**Причины:** локальная business transaction может атомарно сохранить обязательное событие, а Platform даёт общий audit query surface без прямого межсервисного DML и без выдачи runtime всем прав на общую таблицу.

### 5.2. Целевые объекты и поток

- Auth владеет `auth.security_events` для локальных authentication/security decisions (включая MFA reset cooldown). Auth также пишет `auth.audit_outbox` в той же транзакции, что и соответствующая credential/role mutation.
- User владеет `user.staff_audit_events` для User HTTP/request audit и `user.audit_outbox` для центральных бизнес-событий.
- Lessons владеет `lessons.audit_outbox`; событие authoring/publication/review записывается вместе с локальной Lessons transaction.
- Platform владеет `platform.audit_events`, центральной append-only таблицей.
- Platform Audit Ingestor — единственный application writer центрального ledger. Сервисные runtime отправляют outbox event через service-authenticated ingestion API/transport; они не получают прямой INSERT в ledger.
- Отдельный audit reader/API возвращает разрешённый read projection. Ни Auth, ни User, ни Lessons не выполняют произвольный SELECT в чужой outbox или центральной таблице.

### 5.3. Контракт audit event

Минимальные атрибуты события:

| Поле | Семантика |
|---|---|
| event_id | Глобально уникальный idempotency key источника |
| schema_version | Версия формата payload |
| source_service | Auth / User / Lessons |
| actor_type | staff / student / service / system / anonymous |
| actor_id | Opaque stable ID; без внешнего FK |
| action | Нормализованный action/event code |
| entity_type, entity_id | Тип и opaque ID целевого объекта |
| occurred_at | Время события источника |
| received_at | Время ingest в Platform |
| request_id | Идентификатор исходного HTTP/request operation |
| correlation_id | Сквозная цепочка операций |
| causation_id | Предыдущее событие/command, если есть |
| details | Минимальный JSONB payload без secrets и ненужного PII |

### 5.4. Права и consistency

- Runtime может INSERT только в собственный outbox, в рамках соответствующей owner schema и конкретной бизнес-транзакции.
- Runtime не имеет UPDATE/DELETE на `platform.audit_events`; не читает все события других bounded contexts.
- Platform Ingestor может append-only вставить события. Идемпотентность обеспечивается уникальностью `(source_service, event_id)`; повторная доставка безопасна.
- Центральные записи не обновляются и не удаляются runtime. Retention/erasure выполняет только явно выделенная Platform compliance operation по утверждённой политике.
- Ошибка mandatory audit outbox INSERT должна откатить соответствующую локальную business/security transaction. Ошибка доставки в Platform не отменяет уже committed business transaction: outbox сохраняется и повторяется с backoff, alerting и dead-letter/reconciliation.
- Actor/service/request/correlation идентификаторы формируются на доверенной service boundary. Они не принимаются из произвольного body как доказательство identity.
- User student privacy deletion не удаляет центральные Auth/Lessons security events. В audit payload не следует хранить профильные/секретные поля; для удаления PII применяется отдельная согласованная pseudonymization/retention policy.
- Auth MFA-reset cooldown использует собственное `auth.security_events`, а не сетевой запрос к центральному audit ledger.

### 5.5. Последствия и зависимости

Нужно перевести все текущие INSERT/DELETE в `audit_events` на local outbox/API; добавить outbox relay/ingestion, audit schema contract и retention rules. Требуются integration tests: rollback business write при невозможности local outbox insert; duplicate ingest; outage/replay; запрет UPDATE/DELETE; отсутствие утечки secrets; корректные actor/request/correlation IDs.

---

## 6. User / Lessons data boundary

### 6.1. Student identity vs learning identity

- User — единственный owner student identity: student ID, Telegram identity, display/profile, account status, privacy state and business preferences.
- Lessons хранит только внешний opaque student ID в собственных learning rows.
- Lessons не создаёт student identity и не синхронизирует authoritative profile copy.
- Student ID не становится FK на `user.students`, даже при одной PostgreSQL database.
- User может предоставить Lessons минимальный display/status projection через внутренний API; Telegram ID передаётся только при наличии конкретной бизнес-необходимости и caller authorization.

### 6.2. Curator assignment vs enrollment

Эти сущности различны:

- `user.student_curator_assignments` — текущее и историческое бизнес-назначение куратора. Меняет только User.
- `lessons.course_enrollments` — запуск курса конкретным студентом. Меняет только Lessons.
- `lessons.course_enrollment_lessons` — pinned snapshot выбранных lessons/versions на момент старта курса.
- `lessons.lesson_enrollments` — прохождение конкретного урока/версии.
- `lessons.student_answers` — текущий ответ на вопрос в рамках enrollment.
- `lessons.answer_attempts` и `lessons.answer_attempt_options` — история отправок и snapshot payload.
- `lessons.answer_attempt_reviews` — финальное решение куратора по attempt; это Lessons-owned educational decision record.
- `curator_staff_id` в course run может храниться как immutable historical/operational snapshot, но не является source of truth текущего назначения и не даёт права на review.
- Review authorization при записи повторно проверяется через User authorization contract; одной сохранённой curator ID недостаточно.

### 6.3. Какие local copies допустимы в Lessons

Допустимы только данные, нужные для корректности обучения и исторического воспроизведения:

- opaque student ID;
- opaque curator/staff ID как snapshot;
- course/lesson/version IDs и pinned version metadata;
- собственный status/progress/answer/attempt/review state;
- ограниченный profile snapshot (например display label) только при явной необходимости исторического отображения, с timestamp и без статуса источника истины.

Недопустимы как authoritative copies: student account status, Telegram ID, текущий curator assignment, staff roles/permissions, student contact profile и referral ownership. Для них используются User/Auth APIs или явно версионированные read projections.

### 6.4. FK policy

Внутренние FK допустимы только в пределах одного owner schema/bounded context. Примеры: course → category, lesson version → lesson, questions/options → version/question, course run → pinned lessons, answer attempt → answer/enrollment, conversation → participants/messages.

Не создавать cross-service FK:

- Lessons.student_id → User.students.id;
- Lessons.curator_staff_id / reviewer_staff_id → User.staff_profiles или Auth staff account;
- User.staff_profiles.staff_id → Auth staff auth account;
- User role projection → Auth roles;
- Platform audit actor_id → Auth/User/Lessons identity tables.

Вместо них — stable opaque IDs, API validation, idempotent events, reconciliation and explicit deletion semantics. Общая database не отменяет service ownership и не является основанием для cross-context FK.

---

## 7. Service-to-service contracts

Все текущие внутренние service calls используют HTTP и caller-scoped service authentication. gRPC и единый message broker в проверенной базе не обнаружены. В дальнейшем контракты ниже сохраняют HTTP для request/response; durable events используют outbox + idempotent HTTP ingestion/consumer, пока не появится отдельное обоснование для broker.

Timeouts и retry budgets в последней колонке — **целевые рекомендации**, а не утверждение, что они уже реализованы. Текущая конфигурация User Auth client имеет timeout 5 секунд; остальные конкретные timeout/retry значения по всем клиентам аудиты не подтверждают.

| Контракт | Producer → Consumer / состояние | Поля и authorization | Idempotency, timeout/retry, consistency/cache |
|---|---|---|---|
| Staff session validation | Auth → User, Lessons, importDOCX. **Существующий** POST `/internal/v1/auth/session/validate`. | Session token; staff ID, session expiry, auth flags, MFA state, Auth-owned role/permission claims + authz revision. Caller-specific service token и allowlist. Secrets/session token не возвращаются. | Read-only и безопасен к повтору; timeout target 2–3 s, максимум один retry на transient network/5xx. При недоступности — fail closed. Не кэшировать privileged authorization дольше короткого согласованного freshness window. |
| Mini App identity validation | Auth → User, Lessons. **Существующий** POST `/internal/v1/auth/miniapp/session/validate`. | Session token + Telegram init data; Auth возвращает verified Telegram identity/session expiry. | Read-only; timeout 2–3 s; fail closed; replay protection остаётся в Auth/Redis. Не принимать сырые Telegram IDs как proof без Auth validation. |
| Mini App session revoke | User → Auth. **Существующий** POST `/internal/v1/auth/miniapp/sessions/revoke-user`. | Telegram ID, privacy operation ID, requester/correlation metadata; caller = User. | Idempotent по privacy operation ID; timeout 2–3 s; retries с exponential backoff; при отказе deletion workflow остаётся pending. Cache не применяется. |
| Staff provisioning / credentials | User → Auth. **Существующий** POST `/internal/v1/auth/staff/accounts/provision`. | Display/login identifier только в нужном объёме; Auth возвращает staff ID, inactive state и temporary secret one-time. | Требует idempotency key, потому что User orchestrates saga; timeout 3 s; retry с тем же key. Auth account остаётся inactive до завершения User profile + role setup. Temporary secret не логировать и не сохранять в audit details. |
| Staff authentication status/password/MFA | User/admin orchestration → Auth. **Существующие** password reset, PATCH status и MFA reset endpoints. | staff ID, authorized actor ID, reason/confirmation data; Auth повторно проверяет actor authority и свои credential rules. | State-changing commands — operation ID/idempotency key; timeout 3 s; retries только idempotent. Deactivation должна немедленно revoke sessions/challenges в Auth transaction. |
| Staff roles and permissions | User → Auth. **Отсутствует как отдельный write/read API; требуется расширить Auth contracts.** | Grant/revoke role, target staff ID, actor ID, role code, expected/current revision, request/correlation ID. Read endpoint возвращает effective role/permission snapshot and revision. | Versioned optimistic concurrency; идемпотентный command key; timeout 2–3 s; retries 2–3 с jitter. Auth — authoritative writer. User projection обновляется по event. Для sensitive checks stale projection запрещён. UI/cache допустимы только с authz revision и коротким TTL. |
| Staff authorization changed | Auth → User (и при необходимости другие consumers). **Новый durable event contract.** | staff ID, roles/permissions revision, enabled state, changed_at, event ID, schema version. Без credentials/MFA secrets. | Auth transaction пишет outbox; delivery at-least-once; dedupe по event ID + revision; retry/backoff/dead-letter. User хранит derived projection, но не меняет источник. При пропуске события — version reconciliation API. |
| Staff profile | User → Lessons/разрешённые internal consumers. **Требуется выделить из текущей mixed staff_accounts model.** | staff ID, display name, business/employment state, ограниченный Telegram/profile projection; отдельный permission check перед выдачей PII. | Read-only; timeout 2 s; cache display name 30–60 s. Employment/authorization status для security decisions не использовать из stale cache. |
| Student identity | User → Lessons. **Существующие** GET by ID / GET by Telegram ID / learning-context contracts. | student ID, account status, minimum display/profile fields, policy version; Telegram data только по необходимости. | Read-only; timeout 2 s; transient retry один раз; fail closed для inactive/unknown student. Display projection cache до 30 s; status для sensitive write revalidate. |
| Curator assignments and access | User → Lessons. **Существующие** learning-context, ensure assignment, assigned students, learning-access/validate и review-access/validate. | student ID, current curator ID, assignment ID/version, caller staff ID, target enrollment/attempt, allow/deny + reason code. | Assignment commands идемпотентны; access checks не кэшируются для review mutation. Timeout 2–3 s; отказ User означает deny/fail closed. User transaction — source of truth. |
| Referral attribution/catalog validation | User ↔ Lessons. **Существующие** User referral endpoints и Lessons published course/lesson lookup. | Referral token/HMAC stays in User; Lessons получает course/lesson IDs и отвечает published status/title/version metadata. | Lookup read-only; timeout 2 s; при недоступности создание/redeem referral fail closed. Catalog metadata cache допустим короткий срок; final referral redemption проверяет target актуально. |
| Course enrollment and progress | Lessons → student clients/Bots; User → Lessons for cabinet and summaries. **Существующие API surfaces.** | student ID, course ID, lesson/version IDs, enrollment IDs, status/progress summary; mutation caller bound to verified student or authorized staff. | Enrollment start/submit idempotency keys; DB uniqueness required for concurrency. Timeout 2–3 s for commands, up to 5 s for dashboard aggregation. Dashboard summary cache 15–30 s; answer/progress writes not cached. |
| Lesson completion notification | Lessons → User. **Существующий** POST `/internal/v1/users/notifications/lesson-completed`; key сейчас формируется как `lesson-completed-{lessonEnrollmentID}`. | student ID, lesson enrollment ID, completion timestamp, event ID/idempotency key. User resolves current curator/admin recipients и владеет delivery rows. | At-least-once; deterministic idempotency key; timeout 2–3 s; durable retry/outbox и dead-letter/reconciliation требуются. Duplicate event returns original accepted result. Delivery state cache не нужен. |
| Curator review feedback | Lessons → User. **Существующий** curator-review conversation feedback endpoint. | review/attempt ID, student ID, reviewer staff ID, feedback text, target conversation, correlation ID. User проверяет caller и recipient. | Idempotency key = review ID/operation ID; timeout 2–3 s; повтор после timeout не создаёт duplicate message. Review row committed в Lessons до async/remote delivery; retry durable. |
| Conversation and Telegram delivery | Bots → User; Lessons → User for feedback/notification. **Существующие** caller-scoped API and worker endpoints. | Bot key/caller, delivery ID, claim token/lease, recipient, attempt/result; отдельные allowlists for lessons_bot and notifications_bot. | Claim lease + attempt count; complete/fail/retry idempotent по delivery ID + lease token. Timeout 2–3 s; workers retry/backoff; bot не получает DB credential. |
| Audit ingestion | Auth/User/Lessons → Platform. **Новый отсутствующий контракт.** | event ID, source service, schema version, actor/service/request/correlation/causation IDs, action, entity, minimal details. Caller authenticated by dedicated service identity. | At-least-once + dedupe `(source_service,event_id)`; local outbox atomic with business transaction; remote ingest timeout 2 s; retries/backoff/dead-letter. Central ledger append-only. |
| Privacy export/delete | User orchestrates Auth + Lessons + own records. **Существующие** Auth revoke, Lessons export/delete и User privacy flow; reconciliation contract требуется расширить. | privacy operation ID, student ID, requester, stage, per-service result, retention exception. | Saga, не distributed transaction. Каждый command идемпотентен; retry с operation ID; workflow сохраняет progress/error и reconciliation. Недоступность одного сервиса не считается успешным удалением. |

### 7.1. Существующие контракты, которые сохраняются

- Auth staff session validation и Mini App session validation.
- Auth staff account provisioning, password reset, account status update, MFA reset.
- User student identity, learning context, curator assignment/access, assigned-student list, staff identity statistics.
- User referral redemption и Lesson published catalog validation.
- User/Lessons student cabinet, learning progress summaries, privacy export/delete.
- Lessons completion notification to User.
- Lessons curator review feedback to User conversation boundary.
- User API for Telegram receipt, conversation delivery and staff notification delivery workers.
- Lessons Bot and Notifications Bot работают через service APIs, а не напрямую с PostgreSQL.

### 7.2. Контракты, которые требуется расширить или добавить

- Auth grant/revoke role and effective-permission snapshot API.
- Auth → User versioned authorization-changed event + User projection/reconciliation.
- User staff profile projection API после выноса profile fields из staff_accounts.
- Idempotency semantics для staff provisioning, activation/status and privacy workflow.
- Durable retry/reconciliation для Lessons completion event и curator review feedback.
- Platform audit ingestion/read APIs и локальные transactional outboxes.
- Явный ownership/consumer contract для Lessons answer evaluation и Telegraph publishing jobs (в аудите consumer не был обнаружен в Lessons composition root).

### 7.3. Общие правила внутренних вызовов

- Использовать per-caller service credentials и allowlists, уже имеющиеся в Auth/User internal ACL. Не вводить общий shared token для всех сервисов.
- Для новых contracts добавить request ID, correlation ID и schema/API version.
- Read-only GET/validation calls могут повторяться один раз при network/5xx. State-changing commands повторяются только при наличии idempotency key и определённой deduplication retention.
- Отказ Auth в authentication/authorization означает deny. Отказ User в student/curator authorization означает deny. Нельзя превращать timeout в permissive fallback.
- Cache не используется для credentials, MFA, session revocation, текущего curator authorization или окончательного role allow/deny. Кэш допустим для display/catalog/dashboard projections при наличии version/timestamp.
- Вызов другого сервиса не выполняется при удержании локальных DB row locks/long transaction, если это не является строго необходимой частью протокола. В частности, Lessons curator review должен по возможности выполнить User access validation до локального lock/transaction и повторно защитить запись локальным version/precondition contract без удержания lock на время сети.

---

## 8. PostgreSQL database, schemas и namespaces

### 8.1. Сравнение вариантов

| Вариант | Плюсы | Минусы для текущего проекта | Решение |
|---|---|---|---|
| Одна database, schemas по сервисам | Сохраняет C0 `tele_arch`, один migration runner/lock/history, локальные транзакции, единый backup/operations; grants ограничивают owner boundaries. | Требует квалификации SQL и изменения всех explicit `public.*`; одна DB не является физической security boundary. | **Выбран.** |
| Одна database и общая public schema | Меньше изменений текущего SQL/search_path, проще начальный cutover. | Не выражает ownership; легко сохранить случайный cross-service SELECT/UPDATE; grants и RLS сложно доказуемы; explicit public refs закрепляют coupling. | Не выбран как конечная модель. |
| Несколько databases на том же сервере | Сильнее физически разделяет catalogs/privileges; отдельный backup/restore lifecycle. | Текущие DSN/runner заточены под одну `tele_arch`; cross-service calls и миграции сложнее; нет cross-database FKs/transactions; не устраняет необходимость API ownership; мигратор и deployment pipeline сложнее. | Не выбирается сейчас; возможен позже при подтверждённой необходимости изоляции/масштабирования. |

**Решение:** одна database `tele_arch`; схемы `auth`, `user`, `lessons`, `platform`. Это минимально меняет C0 и одновременно даёт отдельные namespace и database grants per owner.

### 8.2. Target layout

~~~text
tele_arch
├── auth
│   ├── staff_auth_accounts
│   ├── staff_roles
│   ├── staff_role_assignments
│   ├── staff_sessions
│   ├── staff_mfa_challenges
│   ├── staff_mfa_recovery_codes
│   ├── staff_mfa_device_rotations
│   ├── security_events
│   └── audit_outbox
├── user
│   ├── students
│   ├── student_curator_assignments
│   ├── staff_profiles
│   ├── staff_authorization_projection  (derived only)
│   ├── staff_referral_codes
│   ├── staff_lesson_referral_codes
│   ├── staff_telegram_link_tokens
│   ├── staff_notification_preferences
│   ├── staff_event_notification_deliveries
│   ├── staff_audit_events
│   ├── conversations / participants / messages / reads
│   ├── conversation_message_deliveries
│   ├── conversation_response_waits
│   ├── student_chat_modes
│   ├── telegram_update_receipts
│   └── audit_outbox
├── lessons
│   ├── course_categories / courses / course_lessons
│   ├── lessons / lesson_versions / lesson_questions
│   ├── question_options / question_criteria / question_common_mistakes
│   ├── bible_passages / question_bible_passages
│   ├── course_enrollments / course_enrollment_lessons
│   ├── lesson_enrollments / student_answers / student_answer_options
│   ├── answer_attempts / answer_attempt_options / answer_attempt_reviews
│   ├── bible_chapters / bible_chapter_telegraph_links
│   ├── bible_chapter_telegraph_jobs
│   └── audit_outbox
├── platform
│   ├── audit_events
│   └── security_context_keys
└── public
    └── tele_arch_schema_migrations
~~~

В реальном DDL каждая relation создаётся отдельным объектом; группировки в дереве выше — только для readability.

### 8.3. Search path и explicit public references

**Факты исходного состояния:**
- Auth readiness явно проверяет `public.*`, а обычные Auth queries в основном unqualified.
- User queries преимущественно unqualified; отдельные обращения явно используют `public.*`, в частности Telegram receipts и staff event notification delivery.
- Lessons queries в исследованных adapters unqualified; Lessons config не задаёт явный search_path.
- Ни один сервис не фиксирует и не проверяет в startup ожидаемый per-service search_path.

**Решение:**
1. Все новые и изменённые queries используют явную квалификацию `auth.*`, `user.*`, `lessons.*`, `platform.*`.
2. В connection options задаётся безопасный фиксированный search_path с `pg_catalog` и только собственной schema, без writable `public` и без чужих service schemas. Qualification остаётся primary rule; search_path — дополнительная защита, а не контракт.
3. SECURITY DEFINER functions имеют собственный fixed search_path и полностью квалифицированные object references.
4. `public` не включается в runtime search_path. В `public` остаётся только Migration Engine history и утверждённые infrastructure compatibility objects.
5. Любое использование `public.*` в application SQL должно быть явно найдено и заменено до cutover. Нельзя рассчитывать, что изменение default search_path автоматически перенесёт explicit `public.*`.

### 8.4. Foreign keys и transaction boundaries

- FK разрешены внутри schema/owner context.
- Cross-service ID хранится как opaque ID и валидируется через API/event. Никаких скрытых cross-schema FK.
- Одна PostgreSQL transaction может технически обратиться к разным schemas, но grants должны не позволять сервису это делать. Наличие общей DB не даёт права объединять bounded contexts одной транзакцией.
- User, Auth и Lessons не используют distributed SQL transaction. Составные процессы — saga/outbox/reconciliation.
- Для локальных транзакций обязательны owner-local writes and audit outbox. Remote HTTP call не является частью DB atomicity.

### 8.5. Последствия и зависимости

Потребуются SQL qualification, per-service pool config/search_path checks, создание схем и отдельные grants. До создания доменных таблиц нужно получить live pg_catalog snapshot любого существующего deployed database: отсутствие domain migration в Git не доказывает отсутствие legacy tables в production.

---

## 9. Database roles and privileges

### 9.1. Правила

- Runtime identities не являются владельцами schemas/tables, не имеют CREATE на schemas и не могут выполнять DDL.
- Сервисный runtime имеет доступ только к собственной schema и к строго ограниченным Platform functions.
- App runtime roles — LOGIN, NOSUPERUSER, NOBYPASSRLS.
- Schema/table owner roles — NOLOGIN, NOSUPERUSER; приложение не может SET ROLE в owner role.
- `tele_arch_migrator` — отдельная migration identity. Она не монтируется в application containers и не используется как runtime.
- `PUBLIC` не получает CREATE/EXECUTE на новые objects по умолчанию. EXECUTE grants на функции выдаются явно.
- Используются column-level grants там, где таблица содержит поля с разной чувствительностью; предпочтительно вынести секретные поля в отдельные relations, как в staff split.

### 9.2. Target role matrix

| Роль | Login / superuser / bypass | Schema/object privileges | Что запрещено |
|---|---|---|---|
| `auth_runtime` | LOGIN / NO / NO | USAGE на `auth`; owner-specific SELECT/INSERT/UPDATE/DELETE только на Auth-owned relations по фактическим repository operations; USAGE на конкретные sequences; EXECUTE на verifier и узкие Auth-owned routines. | Любой доступ к User/Lessons tables; CREATE/ALTER/DROP; чтение Platform key table; миграции; SET ROLE в owner/system roles. |
| `user_runtime` | LOGIN / NO / NO | USAGE на `user`; минимальные DML grants на User relations; SELECT/INSERT/UPDATE на свои student/profile/conversation/delivery rows в пределах RLS; USAGE на конкретные sequences; EXECUTE на verifier и строго определённые User routines. | Auth/Lessons tables; direct staff credential/role SQL; Platform audit ledger direct writes/reads; DDL; generic bypass. |
| `user_system` | **Target: NOLOGIN** / NO / BYPASSRLS | Только owner узкого набора SECURITY DEFINER routines для утверждённых system operations; необходимые object privileges выдаются отдельно и минимально. Не используется как DSN/pool. | Прямое подключение из User process; произвольные query endpoints; использование как универсальный cross-student pool. |
| `lessons_runtime` | LOGIN / NO / NO | USAGE на `lessons`; CRUD только на Lessons-owned relations и row scopes; USAGE конкретных sequences; EXECUTE на verifier и нужные processing routines. | Auth/User tables; direct writes чужих audit/delivery data; DDL; privileged global access. |
| `lessons_system` | **Target: NOLOGIN** / NO / BYPASSRLS | Только owner строго перечисленных SECURITY DEFINER routines для legacy/global jobs, если их нельзя выразить signed actor scope. | Прямой pool в Lessons process; public CatalogRepository reads через bypass; универсальная обработка любых student IDs. |
| `tele_arch_migrator` | LOGIN / NO / NO | CONNECT к `tele_arch`; CREATE/USAGE на target schemas; DDL и ownership transfer в рамках миграционного процесса; запись migration history. | Использование сервисами, application DML, BYPASSRLS, чтение operational secrets, обычные business requests. |
| `auth_owner`, `user_owner`, `lessons_owner`, `platform_owner` | NOLOGIN / NO / NO | Владельцы соответствующих schemas/objects; не используются приложениями. | LOGIN, application credentials и прямой runtime use. |
| `platform_context_verifier` | NOLOGIN / NO / NO | Владеет защищённой context key relation и verifier routine; function reads key internally. | LOGIN, выдача ключа через result, доступ runtime к key table. |
| `platform_audit_ingestor` (новая) | LOGIN / NO / NO | Отдельный Platform process; только append через ingestion routine либо INSERT-only grant на `platform.audit_events` с dedupe constraint. | UPDATE/DELETE, доступ к service-owned business tables, migration DDL. |
| `platform_audit_reader` (опциональная новая) | NOLOGIN или отдельный read-only service LOGIN / NO / NO | SELECT через approved audit API/view и row/classification filters. | Writes, key material, прямой доступ ко всем details без authorization. |

### 9.3. Sequence, schema и function grants

- Schema `USAGE` даётся только соответствующему runtime и approved Platform roles.
- Schema `CREATE` даётся только migrator / owner roles; не runtime и не `PUBLIC`.
- Sequence privileges даются поштучно: USAGE для nextval и только там, где нужно, SELECT для чтения sequence state. Не выдавать ALL SEQUENCES глобально всем приложениям.
- Function EXECUTE: сначала revoke от PUBLIC, затем grant точному runtime role для verifier или named business routine.
- Сервис не получает EXECUTE на generic SQL/function dispatcher.
- Table privileges формируются из CRUD matrix repository adapters; для immutable snapshots и sensitive columns использовать column grants / отдельные tables / triggers по необходимости.
- `auth_runtime` получает права только на Auth schema; `user_runtime` только на User schema; `lessons_runtime` только на Lessons schema. Central audit — через Platform ingest.
- `tele_arch_migrator` не должен владеть application rows. Для последующего изменения owner требуется контролируемая membership в NOLOGIN object owner roles; эта membership не предоставляется runtime.
- `user_system` и `lessons_system` сейчас создаются как LOGIN BYPASSRLS. Target — убрать application login/password use и перевести эти роли в NOLOGIN. BYPASSRLS может оставаться только у NOLOGIN function-owner role для конкретных SECURITY DEFINER functions, а не у connection pool. Альтернатива — полностью убрать BYPASSRLS, когда system operations будут выражены policies/functions без обхода. Наличие BYPASSRLS у роли не ограничивается table grants, поэтому прямой system pool считается недопустимым target.

### 9.4. Readiness contract

Startup/readiness после реализации схем проверяет не только role name и ping, но и:
- current_user + session_user + current_database;
- SUPERUSER/BYPASSRLS expected flags;
- наличие обязательных schemas/tables/versions;
- required grants/sequence/function execute;
- schema/search_path invariant;
- migration compatibility/version;
- RLS enabled/forced state and required policies where applicable;
- состояние обоих пулов, если они ещё существуют в переходный период.

Readiness tests должны обнаруживать несоответствие между фактическими SQL operations и таблицей privileges. Из Auth audit уже известны два конкретных missing readiness checks: `staff_accounts INSERT` и `audit_events SELECT`.

---

## 10. RLS security architecture

### 10.1. Проблема и выбранный механизм

Текущие User/Lessons wrappers устанавливают `app.rls_student_id` и `app.rls_telegram_id` через transaction-local `set_config(..., true)`. Transaction-local lifetime защищает от случайного переноса значения на другое pooled connection после commit/rollback, но GUC — обычная переменная, которую SQL caller может подменить. В коде не найдено HMAC/signature verifier; live policies при этом не проверялись.

**Выбрано:** versioned HMAC-signed transaction context, проверяемый внутри PostgreSQL через Platform verifier. GUC передаёт token, но не является доверенным доказательством identity.

### 10.2. Claims и binding

Подписываемый context содержит как минимум:

- format/version и key ID;
- issuer service и audience/schema/resource/action scope;
- context type: `student`, `actor`, `service` или `system_operation`;
- opaque student ID и/или actor staff ID;
- authenticated caller/service identity;
- request_id и correlation_id;
- transaction ID (`txid_current()`) и backend PID;
- nonce;
- issued_at и short expires_at;
- HMAC-SHA-256 signature по canonical payload.

HMAC сравнивается constant-time. Не подписывать неоднозначную сериализацию: формат claims/canonical encoding версионируется и покрывается test vectors. Нельзя принимать произвольный student ID из клиентского JSON как доверенный subject.

### 10.3. Как устанавливается и проверяется context

1. HTTP/internal middleware сначала проверяет Auth session или service token и определяет trusted caller/subject.
2. Repository начинает transaction. В этой же transaction получает DB transaction ID и backend PID.
3. Доверенный context signer создаёт короткоживущий HMAC token с subject, actor, caller, audience, allowed scope, txid и pid.
4. Token устанавливается только transaction-local. Сырые `app.rls_student_id`/`app.rls_telegram_id` не используются policies как identity proof.
5. RLS policy вызывает Platform verifier; тот валидирует подпись, key ID, expiry, audience, resource/action, transaction ID и backend PID.
6. После commit/rollback token исчезает вместе с transaction-local settings. Token, перехваченный из другой transaction/connection, не проходит txid/pid binding.
7. Отсутствующий, malformed, tampered, expired, wrong-audience или wrong-transaction token означает DENY. Fallback к unsigned GUC запрещён.

### 10.4. Защита ключа

- Signing key находится в secret manager/secret mount trusted signer и в отдельной защищённой DB key relation для verifier.
- DB key relation принадлежит `platform_context_verifier` (NOLOGIN); runtime roles не имеют SELECT/INSERT/UPDATE/DELETE и не могут стать владельцем или членом verifier role.
- Runtime имеет только EXECUTE на verifier function; function возвращает verification result/claims только в объёме, необходимом для policy, но не key material.
- Key table закрыта от PUBLIC и обычных database users. Rotation поддерживает active и previous key IDs на период короткого overlap; revoked/expired key отвергается.
- Tele_arch migration process может создавать/менять DDL verifier по контролируемому owner procedure, но секреты не должны попадать в migration source/checksum/repository.
- HMAC signing key в application secret доступен только trusted context-signing code; database runtime role не может получить его из PostgreSQL. Полная compromise trusted signer/application host находится за пределами гарантии RLS и требует отдельного incident response.

### 10.5. Разделение student / actor / service / system context

- **Student context:** субъект — подтверждённый User student ID, audience — конкретная User/Lessons operation. Нельзя создать student scope только из Telegram ID, переданного request body.
- **Actor context:** Auth-validated staff ID, authz revision и permitted operation. Проверка роли выполняется Auth contract; RLS не заменяет business authorization.
- **Service context:** internal caller identity из per-service token allowlist; scope привязан к нужному API/database operation.
- **System operation context:** выдаётся только для заранее зарегистрированного worker/maintenance operation с точным purpose/resource и коротким сроком. Не существует универсального `system=true` token, позволяющего читать/менять все строки.

RLS отвечает за row isolation и write WITH CHECK; API authorization отвечает за право выполнить бизнес-операцию. Оба уровня обязательны.

### 10.6. BYPASSRLS system operations

- Цель — убрать `user_system` и `lessons_system` из обычных application pools.
- Обычные curator/staff actions используют actor-signed context и политики с проверкой assignment/permission.
- Неизбежные global maintenance/export/erasure/worker операции оформляются как именованные SECURITY DEFINER functions или internal API с узким набором параметров и отдельной авторизацией.
- Function owner — NOLOGIN role; если он имеет BYPASSRLS, он не используется как database login и владеет только нужными routines. Runtime получает EXECUTE на конкретные routines, но не membership/SET ROLE.
- Запрещены generic functions вида «выполни SQL для любого student_id».
- Каждая bypass routine документируется: owner, caller, tables, operations, data scope, authorization, idempotency, negative tests.
- Если operation можно безопасно реализовать обычной policy + signed context, BYPASSRLS не применяется.
- RLS включается и при необходимости FORCE для всех student-sensitive relations. Owner roles не должны иметь runtime login.

### 10.7. Обязательные security tests

- подмена каждого unsigned custom GUC;
- отсутствующий, tampered, expired, wrong-key и wrong-audience HMAC;
- token reuse в другой transaction/connection/backend PID;
- один student не читает/изменяет другого student rows;
- actor без роли не выполняет staff write;
- revoked/old authz revision отклоняется для sensitive operation;
- WITH CHECK не допускает перемещение row в чужой subject;
- User/Lessons runtime не могут SELECT/UPDATE/DELETE Platform key table;
- runtime не может SET ROLE в function-owner/system/migrator;
- System function отрабатывает только разрешённую операцию;
- rollback не оставляет transaction-local context в pooled connection.

---

## 11. Migration architecture

### 11.1. Единая global история, не три независимых version catalogs

**Проблема:** C0 Runner использует numeric six-digit version, один root directory и одну history table. Три независимых migration streams с локальными версиями 1, 2, 3 столкнутся по global PK и checksum history.

**Рассмотренные варианты:**
1. Три service-specific history tables и три runner invocation.
2. Сохранить одну global history и договориться о единой выдаче номеров.
3. Изменить Runner на composite (service, version) identity.

**Выбрано:** вариант 2 на текущем этапе. Runner не меняется в этом архитектурном PR.

**Причины:** сохраняются проверенный C0 implementation, global advisory lock, transaction/checksum behavior и один deployment prerequisite. Разделение ownership выражается filename owner prefix, schema namespace и DDL grants, а не конкурирующими локальными номерными пространствами.

### 11.2. Каталоги и naming

Оставить один каталог и прямые файлы в `db/migrations/`:

~~~text
db/migrations/
  000001_platform_schemas_and_owners.up.sql
  010001_auth_staff_identity_and_roles.up.sql
  020001_user_identity_and_profile.up.sql
  030001_lessons_catalog_and_learning.up.sql
  040001_platform_audit_and_rls_context.up.sql
~~~

Примеры показывают формат и owner prefix, но **не резервируют реально применяемые номера**.

Правила:
- одна global numeric version; уникальна во всём каталоге;
- имя содержит owner prefix: `platform_`, `auth_`, `user_`, `lessons_`;
- владелец файла — тот bounded context, чьи объекты создаются/меняются;
- cross-owner migration допускается только для строго интеграционного platform task и с отдельным review всех владельцев;
- migration SQL создаёт/меняет только approved schema objects и grants;
- application service не запускает миграции самостоятельно.

### 11.3. Version allocation без коллизий при параллельной работе

В Runner нет распределённого allocator или service namespace в ключе history; поэтому одна договорённость «каждый сервис начинает с 1» недопустима.

Применяется централизованный version registry в migration PR workflow:

1. До параллельной работы coordinator резервирует disjoint version ranges для конкретного release batch.
2. В registry фиксируется диапазон, owner service, migration purpose, зависимость и assigned filename.
3. Агент получает конкретный номер или диапазон и не выбирает номер самостоятельно.
4. Независимые Auth/User/Lessons tasks могут проектироваться и писать код параллельно, но migration numbers назначаются центрально.
5. Для базового rollout порядок резервирования должен отражать prerequisite order: Platform prerequisites → Auth baseline → User baseline → Lessons baseline. Поздние Platform changes получают новые global versions выше уже применённых, даже если изменяют Platform schema.
6. CI/catalog validation проверяет duplicate filenames/versions и checksum; review проверяет registry reservation. C0 Runner остаётся последней защитой unique global history.
7. Применённый файл никогда не редактируется/переименовывается. Любое изменение — новая higher-version migration.

Начальные номерные окна для **первого rollout batch** можно зарезервировать отдельно (Platform 000001–009999, Auth 010000–019999, User 020000–029999, Lessons 030000–039999). Это не постоянные per-service version spaces: дальнейшие migrations распределяются центрально из новых свободных диапазонов с учётом dependency order.

### 11.4. Ownership и порядок применения

- Bootstrap/operations provision NOLOGIN owner roles и grants, недоступные приложениям.
- Первая Platform migration создаёт schemas и необходимые shared security primitives.
- Auth migration создаёт Auth-owned tables; User migration — User-owned tables; Lessons migration — Lessons-owned tables.
- Schema/table owner — соответствующий NOLOGIN owner role, не runtime.
- `tele_arch_migrator` напрямую подключается к `tele_arch`; не использует `SET ROLE` внутри migration SQL (Runner это запрещает).
- Runner применяет все pending migrations в ascending numeric order, под одним advisory lock, по одной транзакции на файл.
- Сервисные схемы не создают cross-service FK; поэтому после Platform baseline доменные schemas могут реализовываться параллельно при соблюдении version reservations и API contracts.
- Сервисы не обязаны запускаться после одного только bootstrap: deployment должен запускать migration job, проверять совместимую schema version и только затем запускать зависимости приложений.

### 11.5. Expand / migrate / contract

Для schema split и перехода с public:

1. **Preflight:** снять live snapshot pg_catalog/information_schema: table names, schemas, owners, constraints, indexes, policies, grants, functions, dependencies, sizes and row counts. Сохранить backup/restore point. Не считать текущий Git DDL единственным источником production state.
2. **Foundation:** создать owner roles, schemas, grants, Platform verifier/audit prerequisites. В этот момент старые app SQL остаются в прежнем namespace.
3. **Expand:** создать target relations в auth/user/lessons/platform с constraints, индексацией и RLS. Не удалять legacy objects.
4. **Backfill:** перенести staff fields из `staff_accounts` в Auth account и User profile, сохраняя exact staff IDs; перенести role catalogue/assignments в Auth; сопоставить legacy audit rows с source service/actor metadata насколько это доказуемо. Не придумывать неизвестные значения.
5. **Compatibility:** временно поддержать старые reads через read-only compatibility views/API only там, где это безопасно. Не выдавать User writable grants на Auth legacy tables; не создавать writable aliases между schemas.
6. **Application cutover:** перевести каждое service repository на owner schema/API; убрать explicit public references и неуточнённые foreign relation names; перевести audit writes в local outbox; role operations — через Auth API.
7. **Verification:** сравнить row counts/checksums и критичные aggregates; выполнить API contract, SQL grants, RLS negative/positive tests, outbox replay and rollback tests.
8. **Contract:** отозвать legacy grants, остановить dual read/write, удалить compatibility views/legacy fields/tables только после подтверждения consumer cutover и retention.
9. **Operations:** включить schema-aware readiness, migration version check, monitoring for failed outbox delivery, dead-letter, RLS denial and stale projections.

Поскольку live database не проверялась, нельзя заранее утверждать, что существует legacy data, которую нужно переносить. Если DB пустая — backfill шаг заменяется на чистый bootstrap. Если обнаружены legacy data/objects вне Git migrations — они требуют отдельного reviewed migration plan.

### 11.6. Checksums, transactions и несовместимые изменения

- Сохранить SHA-256 checksum exact bytes, strict immutable migration file policy, one transaction per migration and one history table.
- Не использовать destructive migration без предварительного expand/contract rollout.
- Не редактировать уже применённую migration даже для исправления опечатки; добавить новую migration.
- Runner не даёт automatic down. Rollback — application rollback или forward-fix migration; schema contraction откладывается до подтверждённого cutover.
- Runner запрещает `CREATE INDEX CONCURRENTLY`; для больших production tables нужен maintenance window или отдельное заранее одобренное расширение migration tooling/операционный путь. Не вставлять concurrent operation в текущий transaction-only runner.
- Любая несовместимая schema change должна иметь период, в котором old и new application versions могут работать одновременно либо release должна быть явно coordinated downtime.

### 11.7. Обязательные integration tests каждой domain migration

- runner applies clean database;
- повторный запуск — no duplicate effects;
- version collision is rejected;
- checksum mismatch stops before pending SQL;
- migration failure rolls back DDL and history row;
- object owner/schema and grants equal contract;
- runtime roles cannot CREATE/ALTER/DROP or read another service schema;
- sequence privileges match required insert operations;
- RLS enabled/forced and policy negative tests pass;
- signed context invalid/replay tests pass;
- immutable published versions and answer snapshots protected;
- local audit outbox commit/rollback atomicity;
- audit duplicate ingestion and recovery from Platform outage;
- no cross-service FK and no direct SQL permissions outside owner;
- readiness fails for missing migration/schema/grant/policy prerequisites.

---

## 12. Diagrams

### 12.1. Service data ownership and contract boundaries

~~~mermaid
flowchart LR
  A[Auth Service] -->|owns credentials, MFA, sessions, roles| AS[(auth schema)]
  U[User Service] -->|owns profiles, students, assignments, referrals, conversations| US[(user schema)]
  L[Lessons Service] -->|owns catalog, content, enrollments, answers, reviews| LS[(lessons schema)]
  P[Platform] -->|owns audit ledger and context verifier| PS[(platform schema)]

  U -->|session validation / role commands| A
  L -->|staff session validation| A
  L -->|student identity / curator assignment / access checks| U
  U -->|catalog validation / progress / privacy| L
  L -->|completion and review feedback events| U
  A -->|versioned authorization changed event| U
  A -->|local audit outbox| P
  U -->|local audit outbox| P
  L -->|local audit outbox| P
~~~

### 12.2. PostgreSQL schemas and roles

~~~mermaid
flowchart TB
  DB[(tele_arch)]
  DB --> AU[auth schema]
  DB --> US[user schema]
  DB --> LS[lessons schema]
  DB --> PL[platform schema]
  DB --> PUB[public: migration history only]

  AR[auth_runtime] -->|own-schema DML| AU
  UR[user_runtime] -->|own-schema DML + RLS| US
  LR[lessons_runtime] -->|own-schema DML + RLS| LS
  MIG[tele_arch_migrator] -->|DDL / migrations| DB
  CTX[platform_context_verifier NOLOGIN] -->|verify only| PL
  AUD[platform_audit_ingestor] -->|append only| PL
  SYS[user_system / lessons_system NOLOGIN] -.->|named SECURITY DEFINER only| US
  SYS -.->|named SECURITY DEFINER only| LS
~~~

### 12.3. Durable audit delivery

~~~mermaid
flowchart LR
  TX[Service business transaction] --> OUT[Service-owned audit_outbox]
  OUT --> REL[Outbox relay]
  REL -->|authenticated, at-least-once| API[Platform audit ingestion]
  API --> LEDGER[(platform.audit_events)]
  API --> DEDUPE[Unique source_service + event_id]
  DEDUPE --> LEDGER
~~~

### 12.4. Migration dependency flow

~~~mermaid
flowchart TD
  R[Central version reservation] --> F[Platform foundation migrations]
  F --> A[Auth schema migrations]
  F --> U[User schema migrations]
  F --> L[Lessons schema migrations]
  A --> I[Cross-service contract integration]
  U --> I
  L --> I
  I --> V[Grants, RLS, contract and integration tests]
  V --> DEP[Deployment migration job]
  DEP --> APP[Start/roll services]
  DEP --> H[(public.tele_arch_schema_migrations)]
~~~

---

## 13. Migration and compatibility plan

| Этап | Результат | Зависимости / критерий перехода |
|---|---|---|
| C1-D architecture approval | Утверждены owners, schemas, roles, HMAC model, audit and contracts | Этот документ принят; open decisions закрыты |
| C1-E live catalog and migration preflight | Реальный DB snapshot и таблица расхождений с 46 source references | Нужен доступ к целевой disposable/production-like DB |
| C1-F platform security foundation | Owner roles, schemas, signed-context verifier, audit outbox/ledger infrastructure | C0 runner и security owner review |
| C2 Auth persistence | Auth-owned account/roles/MFA/session/security tables и API contracts | Platform foundation |
| C3 User persistence | User-owned student/profile/assignment/referral/conversation/delivery tables; no direct Auth SQL | Auth contracts for roles/profile provisioning |
| C4 Lessons persistence | Lessons-owned catalog/learning tables; no direct User SQL | Platform verifier + User APIs |
| C5 integration hardening | Cross-service contract tests, outbox retries, privacy reconciliation, readiness, grant/RLS tests | Auth/User/Lessons domain schemas |
| C6 public-schema contraction | Legacy objects/compatibility views removed; only migration history remains in public | All consumers migrated and data reconciled |

Auth, User и Lessons domain implementation могут идти параллельно после утверждения C1-D и Platform baseline, если каждая команда использует свой schema/owner role, уникальные version reservations и только опубликованные HTTP/event contracts. Нельзя параллельно менять одни и те же shared staff/audit objects или выдавать migration numbers самостоятельно.

---

## 14. Risk register

| Риск | Приоритет | Почему | Меры / owner |
|---|---|---|---|
| Нет live PostgreSQL catalog evidence | Critical | Реальные schema/owners/grants/policies/constraints неизвестны; Git отсутствие migrations не доказывает пустую БД. | C1-E preflight + backup + catalog snapshot; Platform/DB owner. |
| staff_accounts field split | Critical | Текущие Auth/User split writes и shared row; потеря/расхождение profile или credential state при миграции. | Stable ID backfill, field mapping, staged cutover, Auth/User reconciliation. |
| Role ownership moves to Auth | High | User currently writes role assignments and has many joins; business flows depend on current role projection. | Auth role APIs, events, User derived projection, stale-revision fail-closed policy. |
| RLS GUC spoofing | Critical | Transaction-local custom GUC не удостоверяет caller identity. | HMAC token + DB verifier + txid/pid binding + negative integration tests. |
| BYPASSRLS pools | Critical | Current user_system/lessons_system login roles bypass all RLS; catalog public read currently uses Lessons system pool. | Convert to NOLOGIN function-owner only; remove system pool usage in service runtime. |
| Shared audit deletion | High | User privacy path currently deletes student-scoped rows in generic audit_events also used by Auth/Lessons. | Central append-only Platform ledger; local outboxes; separate PII retention policy. |
| search_path/public references | High | Unqualified relations and explicit public.* can break or resolve wrong objects after schema split. | Full SQL scan, qualification, fixed search_path, deny runtime CREATE on public. |
| Distributed provisioning | High | Auth inactive account and User profile/role live in separate transactions/services. | Idempotent saga, operation IDs, retry/reconciliation and safe inactive default. |
| Privacy deletion partial completion | High | Auth revoke → Lessons delete → User erase is not atomic. | Persistent privacy operation state, idempotent per-service stages, retry/dead-letter and completion proof. |
| Migration version collisions | High | One six-digit global version PK/history; agents cannot allocate local versions independently. | Central registry and reserved disjoint release ranges. |
| Lesson run/idempotency constraints | High | Lessons audit identifies MAX(run_number)+1 / active-run concurrency and reliance on unverified unique constraints. | Define cardinality; unique constraints/serialization and real PostgreSQL concurrency tests. |
| Lesson immutability | High | Published version and submitted attempt snapshot are guarded in application code; DB enforcement not proven. | Ownership/grants/constraints/triggers; immutable snapshot tests. |
| Audit delivery outage | Medium | Remote Platform unavailable after local transaction. | Local outbox atomic commit, retry/backoff/dead-letter/reconciliation. |
| Missing worker consumers | Medium | Lessons audit did not find registered consumers for answer evaluation / Telegraph jobs in composition root. | Assign worker ownership, deployment and operational contract before those queues are relied on. |
| Migration engine transaction-only limitation | Medium | Current runner rejects concurrent index DDL. | Maintenance window or separate approved online-index mechanism. |

---

## 15. Unresolved decisions / prerequisites

Эти решения не должны быть скрыты предположениями документа:

1. **Live schema state:** существует ли реальная database с legacy tables/data вне C0 repository snapshot; какие точные owners, constraints, indexes, grants, RLS policies и functions развернуты.
2. **Staff lifecycle state mapping:** окончательные значения employment/business status в User и authentication status в Auth; какие UI states требуют изменения обоих сервисов.
3. **Role/permission vocabulary:** полный список role codes, permissions, role-permission mapping и политика последнего administrator; сейчас отчёты подтверждают используемые administrator/curator codes, но не полный DDL catalogue.
4. **Authorization freshness SLA:** максимальная допустимая задержка event projection; какие операции всегда требуют live Auth decision; что делать при недоступности Auth.
5. **Profile PII contract:** какие staff/student fields Lessons и Bots действительно должны видеть, в каком минимальном DTO и на какой срок допускается cache.
6. **Audit legal retention:** сроки хранения security/business events, допустимая pseudonymization и основания удаления/неудаления student-linked audit data.
7. **HMAC implementation prerequisite:** доступность/разрешённость pgcrypto или другого проверенного PostgreSQL verifier; canonical token format; signer deployment and key rotation ownership. Не включать extension автоматически без environment verification.
8. **System operation inventory:** точный перечень текущих User/Lessons calls, которым действительно нужен cross-student/system scope; каждая операция должна получить отдельное решение и test.
9. **Lessons concurrency/business invariants:** допустимое число active/paused course runs и standalone lesson enrollments; exact idempotency constraints; review correction policy.
10. **Outbox/worker deployment:** кто запускает Platform Audit Ingestor, Auth authorization event relay, Lessons evaluator и Telegraph job consumer; retry/dead-letter monitoring.
11. **Large-table migration strategy:** размеры реальных legacy tables; нужны ли maintenance windows, staged backfills или отдельное online index tooling.
12. **Data deletion workflow:** точная retention exception для reviews/attempts/audit and способ доказуемо завершить distributed privacy erase.

Эти вопросы являются prerequisites для соответствующих последующих этапов; они не отменяют уже принятые owner boundaries.

---

## 16. Decision log

| ID | Проблема | Рассмотренные варианты | Выбранное решение | Последствия и следующие зависимости |
|---|---|---|---|---|
| ADR-DB-01 | Общая БД без выраженного ownership | Одна public schema; одна DB + service schemas; несколько DB | Одна DB `tele_arch`, schemas auth/user/lessons/platform | Нужны qualification, schema grants и migration preflight. |
| ADR-DB-02 | Split-write `staff_accounts` | Auth owner; User owner; одна таблица/API; split | Разделить Auth credentials и User staff profile | Staff ID сохраняется; старую relation cut over/backfill; User profile API. |
| ADR-DB-03 | User writes roles, Auth reads roles | User-owned roles + Auth client; Auth-owned roles; new IAM service | Auth owns authorization; User uses APIs and derived projection | Новые Auth role APIs/events; User SQL joins removed. |
| ADR-DB-04 | Shared mutable `audit_events` | Shared grants; only local audit; local outbox + central ledger | Hybrid: service outboxes + Platform append-only ledger | New Platform ingestion, local audit outboxes, retention rules. |
| ADR-DB-05 | User/Lessons student context trusts custom GUC | Unsigned GUC; HMAC verified in DB; application-only authorization | HMAC-signed transaction context with DB verifier | Protected key storage, tx binding, policies and security tests. |
| ADR-DB-06 | System pools bypass all RLS | Keep login BYPASSRLS pools; remove bypass completely; no-login function owners | Remove direct system pools; NOLOGIN narrowly-scoped function owners where unavoidable | Refactor system operations; audit every privileged function. |
| ADR-DB-07 | Migration number collision | Per-service catalogs; Runner change; one global allocator | One global six-digit sequence + reservation registry | Coordinator reserves disjoint ranges; single runner/history retained. |
| ADR-DB-08 | Cross-service foreign keys | Cross-schema FKs; opaque IDs + contracts | Opaque IDs and API/event validation | No hidden DB coupling; reconciliation is explicit. |

---

## 17. Final architecture acceptance criteria

Архитектура считается готовой к domain implementation, когда выполнены все пункты:

- Каждая из 46 текущих relation names имеет ровно один target owner либо явно определённый Platform owner; mixed `staff_accounts` заменяется двумя owner-specific tables.
- Auth owns credentials, MFA, sessions and authorization roles/assignments; User owns staff business profile, students, curator assignments, referrals, Telegram linking, conversations and delivery; Lessons owns all catalog/learning/Bible relations; Platform owns central audit.
- В User/Lessons/Auth нет прямого SQL доступа к чужим service schemas.
- Внешние ID не связаны cross-service FK.
- `public` не является доменным namespace; все explicit `public.*` references учтены в cutover plan.
- Runtime roles не имеют CREATE/DDL и BYPASSRLS; system BYPASS identities не используются в login pools.
- Signed RLS context проверяется PostgreSQL и не может быть создан обычным runtime DB user.
- Audit outbox входит в локальную transaction; центральный ledger append-only и idempotent.
- Migration files share one globally unique six-digit version space; version registry prevents parallel collisions.
- Все contracts имеют producer/consumer, auth, payload, idempotency, timeout/retry, consistency/cache and outage behavior.
- Live DB catalog preflight закрывает все неизвестные physical schema/grant/policy facts до первой domain migration.

**Заключение:** на основе трёх source audits и фактического C0 выбранная модель устраняет split ownership Auth/User, отделяет business profile от authentication/authorization, сохраняет границу User/Lessons, выделяет Platform audit и задаёт безопасный способ перейти от общей `public` схемы к service schemas. Документ является архитектурным контрактом; его решения не считаются реализованными, пока отдельные миграционные и application tasks не пройдут перечисленные acceptance criteria.
