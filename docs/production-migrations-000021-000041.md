# Production migration runbook: 000021–000041

Документ дополняет [production deployment checklist](production-deployment.md). Он описывает обновление существующей PostgreSQL-базы до схемы текущего кода (migration version 41). Процедура рассчитана на плановое окно обслуживания и предварительно проверенную staging-копию. Она не является разрешением запускать обновление на VPS без отдельного согласования.

## 1. Критические правила

1. Сначала полностью повтори обновление на staging, восстановленной из свежего production backup. Используй те же версии образов, SQL-миграции, схему секретов и настройки PostgreSQL. Не ограничивайся тестовой пустой базой.
2. Перед production-окном сохрани проверенную резервную копию по разделу 5 основного deployment checklist и убедись, что её можно прочитать через pg_restore --list. Для критического релиза заранее проверь восстановление по разделу 6 основного checklist.
3. На время применения миграций оставь один экземпляр backend. Останови backend и frontend до миграций, чтобы старый код не работал одновременно с новой схемой и не запускал фоновые обработчики.
4. Не редактируй уже применённые SQL-миграции. Ошибки исправляй новой миграцией или новой версией приложения.
5. Не запускай migrate down в production, не используй down -v, DROP DATABASE, docker compose down -v, volume rm или очистку Docker volumes как способ обновления/отката.
6. Никогда не снимай dirty-флаг, не меняй schema_migrations вручную и не выполняй migrate force только для того, чтобы команда up «прошла». Сначала установи фактическое состояние DDL и данных.
7. Изменения 000021, 000022 и 000040 имеют необратимые аспекты. Для них нельзя рассчитывать на down-миграцию как на способ возврата.
8. Не публикуй дамп, SQL-вывод с персональными данными, реферальные коды, секреты, MFA ciphertext, пароли или полный .env в CI artifacts, issue или логи.

## 2. Разделяй чистую установку и обновление существующей БД

### Чистая установка

Для нового пустого PostgreSQL volume выполняй первоначальный bootstrap ролей по основному deployment checklist: postgres → db-roles → migrate → backend → frontend. На этом этапе скрипт backend/db/bootstrap/001_roles.sql создаёт роли, выдаёт базовые права и устанавливает владельца объектов.

### Уже работающая база

**Не запускай db-roles повторно как обычный шаг релиза.** Скрипт 001_roles.sql идемпотентен с точки зрения создания ролей и сохранения строк, но он повторно нормализует владельцев и базовые ACL; в частности, снова выдаёт bible_runtime SELECT/INSERT/UPDATE на все таблицы. Это способно отменить ограничения, введённые 000026, 000030 и последующими миграциями.

Для обновления:
- Убедись, что postgres и redis работают и healthy.
- Убедись, что существуют bible_runtime, bible_system и bible_migrator с ожидаемыми атрибутами и членством.
- Убедись, что bible_migrator имеет доступ к базе и владеет schema_migrations и объектами приложения.
- Не пытайся «починить» отсутствующую роль запуском полного db-roles на текущей production-схеме. Останови релиз и подготовь отдельное, минимальное изменение только ролей/членства/пароля, затем повтори проверки ACL. Это отдельная DBA-операция, которую надо предварительно отрепетировать на staging.

Проверка ролей перед обновлением:

~~~sql
SELECT rolname, rolsuper, rolcreatedb, rolcreaterole, rolinherit,
       rolreplication, rolbypassrls
FROM pg_roles
WHERE rolname IN ('bible_runtime', 'bible_system', 'bible_migrator')
ORDER BY rolname;

SELECT pg_has_role('bible_system', 'bible_runtime', 'USAGE')
       AS system_inherits_runtime,
       pg_has_role('bible_runtime', 'bible_system', 'USAGE')
       AS runtime_inherits_system;

SELECT has_table_privilege('bible_runtime', 'public.schema_migrations', 'SELECT')
       AS runtime_can_read_migration_ledger,
       has_table_privilege('bible_system', 'public.schema_migrations', 'SELECT')
       AS system_can_read_migration_ledger;
~~~

Ожидается:
- bible_runtime: LOGIN, NOSUPERUSER, NOCREATEDB, NOCREATEROLE, NOREPLICATION, NOBYPASSRLS, NOINHERIT.
- bible_system: отдельный LOGIN, NOSUPERUSER, NOCREATEDB, NOCREATEROLE, NOREPLICATION, BYPASSRLS, INHERIT.
- bible_system наследует bible_runtime; bible_runtime не наследует bible_system.
- bible_migrator: LOGIN, NOSUPERUSER, NOCREATEDB, NOCREATEROLE, NOREPLICATION, NOBYPASSRLS, NOINHERIT.
- runtime и system не имеют доступа к public.schema_migrations.
Если результат отличается, не продолжай миграции: сначала исправь причину в отдельной процедуре и повтори аудит ролей.

## 3. Что меняют миграции 000021–000041

Таблица ниже отражает фактические SQL-изменения текущего набора миграций. Предварительные проверки для 000027, 000035, 000037, 000038 и 000039 выполняй до окна обслуживания, а затем повторяй на staging после тестового обновления.

| Миграция | Изменение и эксплуатационный риск |
|---|---|
| 000021 secure staff referral codes | Заменяет прежние предсказуемые staff referral-коды случайными. Старый формат нельзя безопасно восстановить: down намеренно завершается ошибкой. После релиза проверь новые ссылки и при необходимости обнови/перевыдавай старые ссылки сотрудникам. |
| 000022 Telegram start parameter length | Сокращает значения code до формата, помещающегося в Telegram start-параметр. Down намеренно запрещён: длинные параметры не подходят для Telegram deep links. Не запускай старую версию приложения между 000021 и 000022. |
| 000023 staff auth version | Добавляет auth_version для контроля актуальности MFA challenge и удаляет незавершённые staff_mfa_challenges. Сотрудникам с незавершённой MFA-проверкой потребуется начать её заново; сохранённые MFA-секреты аккаунтов миграция не удаляет. |
| 000024 staff session metadata | Добавляет user_agent и ip_address к staff_sessions. Существующие сессии сохраняются с NULL-метаданными. |
| 000025 student data RLS | Включает и принудительно применяет RLS на ученических, учебных и conversation-таблицах. До 000036 функция ещё содержит legacy-проверку GUC; не оставляй старый backend работающим между миграциями этого пакета. Down отключает RLS и удаляет политики, поэтому в production не применять. |
| 000026 runtime DML least privilege | Ограничивает права bible_runtime: обычный DML, точечные DELETE и отсутствие доступа к migration ledger/role catalogue настраиваются отдельно. Down — no-op, он специально не возвращает широкие UPDATE/DELETE. |
| 000027 staff MFA secret constraints | Проверяет наличие корректного ciphertext у всех аккаунтов с включённой MFA, удаляет только некорректные незавершённые enrollment challenges и вводит CHECK constraints. При найденной проблеме миграция останавливается; сначала проведи штатный аудируемый MFA reset затронутому аккаунту. Не отключай MFA массово для прохождения миграции. |
| 000028 Telegram update receipts | Создаёт таблицу дедупликации входящих Telegram update с lease/processing-полями и индексом обработанных записей. |
| 000029 Telegram receipt runtime grants | Даёт runtime доступ к receipt-таблице и узкую SECURITY DEFINER-функцию очистки записей старше 48 часов. Не расширяй права DELETE на таблицу для обхода ошибок очистки. |
| 000030 staff audit events | Создаёт журнал staff-действий с индексами и append-only правами для runtime. Проверяй, что backend пишет события и runtime не может изменять/удалять историю. |
| 000031 student personal data privacy | Добавляет точечные DELETE-права для процедуры удаления данных ученика. Они должны работать совместно с FORCE RLS из 000025; не выдавай глобальные DELETE или BYPASSRLS роли runtime. |
| 000032 referral course mode policy | Добавляет curator-only referral code и course_mode_policy. Существующие запуски курса сохраняют уже зафиксированный режим; новая политика определяет будущий выбор режима. |
| 000033 Telegram receipt bot scope | Меняет первичный ключ receipt на пару (bot_key, update_id), существующие записи получают bot_key=learning. Проверь, что новые боты используют собственный bot_key и не конфликтуют с основным ботом. |
| 000034 staff audit sequence privilege | Сужает доступ runtime к audit identity sequence до USAGE; SELECT и UPDATE должны отсутствовать. |
| 000035 answer-attempt enrollment consistency | Проверяет соответствие enrollment у answer_attempt и student_answer, затем вводит composite FK. Миграция берёт блокировки таблиц и прерывается при несоответствиях, не исправляя и не удаляя строки. |
| 000036 separate runtime/system RLS roles | Требует отдельную bible_system с BYPASSRLS и членством в bible_runtime; bible_runtime остаётся без BYPASSRLS. Удаляет доверие к user-settable app.rls_system_access. Установи новый backend одновременно с завершением миграционного окна; не откатывай security boundary. |
| 000037 course enrollment lesson course integrity | Проверяет, что каждый snapshot-урок принадлежит курсу соответствующего enrollment, заполняет course_id, добавляет composite FK и trigger. Миграция блокирует связанные таблицы и останавливается при несоответствиях; не удаляй учебный прогресс для обхода ошибки. |
| 000038 course publication timestamp consistency | Требует published_at=NULL для draft и NOT NULL для published/archived. Блокирует записи в courses на время проверки и установки CHECK; предварительно согласуй исправление несогласованных курсов. |
| 000039 conversation delivery sent recipient integrity | Для отправленной staff-channel доставки требует recipient_staff_id. Telegram-доставки и ещё не отправленные/failed/cancelled записи могут иметь NULL. Не назначай неизвестного получателя произвольно. |
| 000040 staff referral legacy code HMAC | Добавляет keyed HMAC-хранение старых legacy referral bearer-кодов. Backend выполняет одноразовую конвертацию и очищает plaintext в транзакции. Down намеренно запрещён. STAFF_REFERRAL_HMAC_KEY должен быть настроен до старта нового backend, сохранён вне БД и оставаться стабильным. Не создавай новый ключ для уже работающей базы. |
| 000041 query index alignment | Добавляет индекс для выбора последнего подходящего course enrollment и перестраивает индекс истории answer_attempts с id как tie-breaker. Оцени размер БД, свободное место и время блокировок на staging; индексы создаются обычным CREATE INDEX, не CONCURRENTLY. |

Миграции 000021/000022 меняют существующие referral codes. Миграция 000040 отдельно переводит прежние legacy-коды на keyed HMAC. Для набора целиком обязательно тестируй реферальный сценарий с новой ссылкой после установки backend. Не считай, что старые ссылки всех типов автоматически сохранят работоспособность: результат зависит от того, к какому полю и поколению кода относится ссылка.

## 4. Предварительная проверка данных

Выполняй запросы через PostgreSQL с правами оператора/администратора, не от bible_runtime. Запросы выводят только количество проблемных строк или агрегаты, а не содержимое секретов.

~~~sql
-- 000027: enabled MFA account must have a sufficiently long encrypted secret.
SELECT count(*) AS invalid_enabled_mfa_accounts
FROM public.staff_accounts
WHERE mfa_enabled = TRUE
  AND (mfa_secret_ciphertext IS NULL
       OR octet_length(mfa_secret_ciphertext) < 48);

-- 000035: answer attempt and referenced answer must belong to same enrollment.
SELECT count(*) AS mismatched_answer_attempts
FROM public.answer_attempts AS attempt
JOIN public.student_answers AS answer
  ON answer.id = attempt.answer_id
 AND answer.question_id = attempt.question_id
WHERE answer.enrollment_id <> attempt.enrollment_id;

-- 000037: every frozen course lesson must be in its enrollment's course.
SELECT count(*) AS invalid_course_lesson_snapshots
FROM public.course_enrollment_lessons AS snapshot
JOIN public.course_enrollments AS enrollment
  ON enrollment.id = snapshot.course_enrollment_id
WHERE NOT EXISTS (
    SELECT 1
    FROM public.course_lessons AS curriculum
    WHERE curriculum.course_id = enrollment.course_id
      AND curriculum.lesson_id = snapshot.lesson_id
);

-- 000038: course lifecycle status and publication timestamp must agree.
SELECT count(*) AS invalid_course_publication_rows
FROM public.courses
WHERE NOT (
    (status = 'draft' AND published_at IS NULL)
    OR (status IN ('published', 'archived') AND published_at IS NOT NULL)
);

-- 000039: sent non-Telegram staff-channel deliveries need a recipient.
SELECT count(*) AS sent_staff_deliveries_without_recipient
FROM public.conversation_message_deliveries
WHERE channel <> 'telegram'
  AND delivery_status = 'sent'
  AND recipient_staff_id IS NULL;
~~~

Все значения должны быть 0. При ненулевом результате не запускай миграцию, пока записи не изучены и не исправлены отдельной согласованной операцией с сохранением данных. SQL миграции повторяет preflight и выдаёт первые проблемные ID в тексте ошибки. Не копируй эти ID или персональные данные в публичные логи.

Дополнительно:
- Для 000021/000022 посчитай число staff_referral_codes и проверь, что после обновления новые ссылки укладываются в формат Telegram.
- Для 000033 зафиксируй количество receipt-записей до обновления; после миграции ожидай их под bot_key=learning.
- Для 000040 проверь наличие правильного стабильного STAFF_REFERRAL_HMAC_KEY в secret store до запуска нового backend.
- Для 000041 проверь объём таблиц course_enrollments и answer_attempts, запас свободного места для индексов и приемлемую длительность на staging.
- Проверь место под backup, WAL и временные файлы PostgreSQL. Не начинай релиз при заполненном диске или нехватке места для индексов.

## 5. Порядок production-обновления

Выполняй команды из каталога проекта на VPS. Перед началом зафиксируй release commit/tag, версии образов и текущую версию миграции. Убедись, что на сервере именно тот код, который прошёл CI и staging.

### Получение и фиксация версии релиза на VPS

Каждое обновление начинается с получения именно того коммита, который прошёл CI и staging. Не собирай production-образы из случайного локального состояния и не обновляйся автоматически до произвольного последнего коммита.

Из каталога Git-репозитория на VPS:

~~~bash
# Рабочее дерево должно быть чистым; при выводе команды остановить
git status --short
test -z "$(git status --porcelain)" || {
  echo "Рабочее дерево не чистое; останови релиз и сохрани локальные изменения отдельно."
  exit 1
}

# Используй main; не создавай release/feature-ветку для обычного обновления.
git switch main
git fetch --prune origin main
git pull --ff-only origin main

# Вставь полный SHA одобренного commit, который прошёл CI и staging.
EXPECTED_RELEASE_COMMIT="ВСТАВЬ_ПОЛНЫЙ_SHA_РЕЛИЗНОГО_КОММИТА"
ACTUAL_RELEASE_COMMIT="$(git rev-parse HEAD)"
test "$ACTUAL_RELEASE_COMMIT" = "$EXPECTED_RELEASE_COMMIT" || {
  echo "HEAD не совпадает с одобренным release commit; сборку и обновление не продолжать."
  exit 1
}

git log -1 --oneline
docker compose config --quiet
~~~

Если git switch, git pull --ff-only или проверка SHA завершилась ошибкой, не используй git reset --hard, не удаляй локальные файлы и не пытайся подогнать checkout. Сначала выясни причину. Если удалённый main уже ушёл дальше одобренного SHA, не разворачивай новый коммит автоматически: дождись одобрения новой версии и повторной staging-проверки.

После проверки SHA сохрани его в change record. Только затем выполняй сборку:

~~~bash
docker compose build backend frontend migrate
~~~

Команда docker compose build использует исходники из текущего checkout. Поэтому если пропустить git fetch / git pull и проверку SHA, можно случайно пересобрать прежнюю версию. Не используй docker compose pull вместо Git update, если не работаете с заранее опубликованными и зафиксированными image tags/digests: он не обновляет исходный checkout и не выбирает миграции.

### До окна обслуживания

1. Собери новые backend/frontend/migrate images до остановки пользователей, чтобы сборка не удлиняла окно:

       docker compose build backend frontend migrate

2. Выполни предварительные SQL-проверки из раздела 4.
3. Убедись, что роли из раздела 2 корректны. Не запускай db-roles.
4. Выполни backup по разделу 5 основного deployment checklist; проверь ненулевой размер, pg_restore --list и checksum.
5. Зафиксируй текущее состояние миграций:

       docker compose exec -T postgres sh -ec 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -v ON_ERROR_STOP=1 -c "SELECT version, dirty FROM public.schema_migrations"'

   Для этого набора ожидается исходная версия не выше 41 и dirty=false. Если версия уже 41, этот набор применён; не запускай force или повторное применение. Если версия выше 41, используй runbook релиза соответствующего более нового кода.

### В окне обслуживания

1. Останови приём пользовательского трафика и backend workers:

       docker compose stop frontend backend

2. Убедись, что PostgreSQL и Redis здоровы:

       docker compose ps

   Не продолжай, если PostgreSQL не healthy, Redis не healthy или есть незавершённые операции backup.

3. Запусти только мигратор, без автоматического запуска зависимого db-roles:

       docker compose --profile tools run --rm --no-deps migrate

   Команда использует golang-migrate и применяет все pending up-миграции последовательно. Не запускай API, пока она не завершилась успешно. Сохрани итоговый код завершения и версию.

4. Сразу проверь состояние:

       docker compose exec -T postgres sh -ec 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -v ON_ERROR_STOP=1 -c "SELECT version, dirty FROM public.schema_migrations"'

   Для кода текущего релиза ожидается version=41 и dirty=false. Если миграция упала или dirty=true, остановись и перейди к разделу 7. Не запускай backend и не повторяй команду вслепую.

5. Запусти новый backend без dependencies, чтобы Compose не запускал db-roles повторно:

       docker compose up -d --no-deps backend

6. Дождись healthy backend и проверь локальную readiness:

       docker compose ps backend
       curl -fsS http://127.0.0.1:8080/health/ready

   Если используется нестандартный BACKEND_PORT, обращайся к настроенному localhost-порту. Не запускай frontend при неуспешной readiness.

7. После успешной readiness запусти frontend:

       docker compose up -d --no-deps frontend
       docker compose ps

8. Проверь публичный HTTPS endpoint, Telegram Mini App, staff cabinet и пользовательские сценарии из раздела 6. Не удаляй backup до подтверждения результата и принятия решения о завершении релиза.

## 6. Проверки после миграций

### Migration ledger и роли

~~~sql
SELECT version, dirty FROM public.schema_migrations;

SELECT rolname, rolsuper, rolcreatedb, rolcreaterole, rolinherit,
       rolreplication, rolbypassrls
FROM pg_roles
WHERE rolname IN ('bible_runtime', 'bible_system', 'bible_migrator')
ORDER BY rolname;

SELECT pg_has_role('bible_system', 'bible_runtime', 'USAGE')
           AS system_inherits_runtime,
       pg_has_role('bible_runtime', 'bible_system', 'USAGE')
           AS runtime_inherits_system,
       has_table_privilege('bible_runtime', 'public.schema_migrations', 'SELECT')
           AS runtime_reads_ledger,
       has_table_privilege('bible_system', 'public.schema_migrations', 'SELECT')
           AS system_reads_ledger;
~~~

Ожидается version=41, dirty=false; роли соответствуют разделу 2; system_inherits_runtime=true; runtime_inherits_system=false; runtime_reads_ledger=false; system_reads_ledger=false.

### RLS

~~~sql
SELECT c.relname, c.relrowsecurity, c.relforcerowsecurity
FROM pg_class AS c
JOIN pg_namespace AS n ON n.oid = c.relnamespace
WHERE n.nspname = 'public'
  AND c.relname IN (
    'students', 'student_curator_assignments', 'student_chat_modes',
    'course_enrollments', 'course_enrollment_lessons', 'lesson_enrollments',
    'student_answers', 'student_answer_options', 'answer_attempts',
    'answer_attempt_options', 'answer_attempt_reviews', 'conversations',
    'conversation_participants', 'conversation_messages',
    'conversation_message_reads', 'conversation_message_deliveries',
    'conversation_response_waits'
  )
ORDER BY c.relname;
~~~

Для перечисленных таблиц ожидаются relrowsecurity=true и relforcerowsecurity=true. Проверь также функционально: bible_runtime с контекстом ученика видит только его данные; запрос без student scope не раскрывает чужие строки; bible_system выполняет только ожидаемые доверенные операции. Не используй пользовательский GUC app.rls_system_access как обход RLS.

### ACL и audit

~~~sql
SELECT
  has_table_privilege('bible_runtime', 'public.staff_roles', 'SELECT')
      AS runtime_reads_staff_roles,
  has_table_privilege('bible_runtime', 'public.staff_roles', 'UPDATE')
      AS runtime_updates_staff_roles,
  has_table_privilege('bible_runtime', 'public.staff_audit_events', 'SELECT')
      AS runtime_reads_audit,
  has_table_privilege('bible_runtime', 'public.staff_audit_events', 'INSERT')
      AS runtime_inserts_audit,
  has_table_privilege('bible_runtime', 'public.staff_audit_events', 'UPDATE')
      AS runtime_updates_audit,
  has_table_privilege('bible_runtime', 'public.staff_audit_events', 'DELETE')
      AS runtime_deletes_audit,
  has_sequence_privilege('bible_runtime', 'public.staff_audit_events_id_seq', 'USAGE')
      AS runtime_audit_sequence_usage,
  has_sequence_privilege('bible_runtime', 'public.staff_audit_events_id_seq', 'SELECT')
      AS runtime_audit_sequence_select,
  has_sequence_privilege('bible_runtime', 'public.staff_audit_events_id_seq', 'UPDATE')
      AS runtime_audit_sequence_update;
~~~

Ожидается: runtime_reads_staff_roles=true, runtime_updates_staff_roles=false; runtime_reads_audit=true, runtime_inserts_audit=true, runtime_updates_audit=false, runtime_deletes_audit=false; runtime_audit_sequence_usage=true, runtime_audit_sequence_select=false, runtime_audit_sequence_update=false.

### Данные, ссылки, receipts и индексы

~~~sql
-- 000027
SELECT count(*) AS invalid_enabled_mfa_accounts
FROM public.staff_accounts
WHERE mfa_enabled = TRUE
  AND (mfa_secret_ciphertext IS NULL OR octet_length(mfa_secret_ciphertext) < 48);

-- 000035
SELECT count(*) AS mismatched_answer_attempts
FROM public.answer_attempts AS attempt
JOIN public.student_answers AS answer
  ON answer.id = attempt.answer_id
 AND answer.question_id = attempt.question_id
WHERE answer.enrollment_id <> attempt.enrollment_id;

-- 000037
SELECT count(*) AS invalid_course_lesson_snapshots
FROM public.course_enrollment_lessons AS snapshot
JOIN public.course_enrollments AS enrollment
  ON enrollment.id = snapshot.course_enrollment_id
WHERE NOT EXISTS (
  SELECT 1 FROM public.course_lessons AS curriculum
  WHERE curriculum.course_id = enrollment.course_id
    AND curriculum.lesson_id = snapshot.lesson_id
);

-- 000038
SELECT count(*) AS invalid_course_publication_rows
FROM public.courses
WHERE NOT (
  (status = 'draft' AND published_at IS NULL)
  OR (status IN ('published', 'archived') AND published_at IS NOT NULL)
);

-- 000039
SELECT count(*) AS sent_staff_deliveries_without_recipient
FROM public.conversation_message_deliveries
WHERE channel <> 'telegram'
  AND delivery_status = 'sent'
  AND recipient_staff_id IS NULL;

-- 000033: old receipts should remain scoped to the learning bot.
SELECT bot_key, count(*) FROM public.telegram_update_receipts
GROUP BY bot_key ORDER BY bot_key;

-- 000040: after the new backend startup conversion, legacy plaintext must be gone.
SELECT count(*) AS remaining_legacy_plaintext
FROM public.staff_referral_codes
WHERE legacy_code IS NOT NULL;

-- 000041: both indexes must exist and be valid.
SELECT indexrelid::regclass AS index_name, indisvalid
FROM pg_index
WHERE indexrelid IN (
  'public.course_enrollments_student_course_latest_idx'::regclass,
  'public.answer_attempts_history_idx'::regclass
);
~~~

Все счётчики целостности должны быть 0; remaining_legacy_plaintext должен быть 0 после успешного старта версии приложения с HMAC-конвертацией. В списке индексов должны присутствовать обе строки с indisvalid=true. Если в Telegram receipt table есть новые bot_key, проверь разделение по каждому боту и отсутствие повторной обработки одного update_id в пределах одного bot_key.

### Функциональная проверка

Используй тестовые аккаунты/сущности, не выполняй разрушительные проверки на реальных учениках:
- вход сотрудника с TOTP и recovery code; незавершённая MFA-проверка корректно начинается заново;
- просмотр двух тестовых учеников: runtime-сессия каждого не получает данные второго ученика;
- доверенная операция backend использует bible_system, а не GUC-обход в bible_runtime;
- создание referral и прохождение Telegram deep link для обоих вариантов режима; уже существующий course enrollment сохраняет свой режим;
- обработка Telegram update идемпотентна; одинаковый update_id в разных bot_key не конфликтует;
- staff audit event появляется после тестового действия и не может быть изменён/удалён runtime;
- тестовая процедура удаления данных ученика работает только в scope этого ученика;
- staff notification delivery сохраняет recipient_staff_id у отправленного сообщения;
- backend/frontend остаются healthy, /health/ready и публичный HTTPS endpoint отвечают без ошибок.

## 7. Восстановление при сбое

### Миграция завершилась ошибкой или dirty=true

1. Не запускай backend и не открывай frontend для пользователей.
2. Зафиксируй версию приложения, migration version/dirty, точную ошибку, состояние контейнеров и время сбоя. Не сохраняй в логах секреты или содержимое пользовательских данных.
3. Сохрани копию текущего состояния БД отдельно, прежде чем проводить любые действия восстановления.
4. Определи, какая миграция остановилась, и проверь её SQL целиком, фактическое наличие таблиц/колонок/constraints/indexes и транзакционное состояние PostgreSQL. Не предполагай, что все операции миграции применились или что ничего не применилось.
5. Если ошибка — предусмотренный preflight отказ 000027/000035/000037/000038/000039, устрани перечисленную проблему отдельным согласованным изменением данных, сохраняя исходные пользовательские записи, затем повтори тест на staging. На production повторяй миграцию только после подтверждения фактического состояния и причины отказа.
6. Если состояние миграции неоднозначно, не выполняй force и не меняй schema_migrations вручную. Восстанавливай проверенный backup в отдельный PostgreSQL instance/volume, проверяй ACL, роли, MFA-расшифровку и readiness по основному deployment checklist. Переключение production на восстановленную БД — отдельное решение оператора после проверки.

### Миграция прошла, но приложение не запускается

Не запускай старую версию backend автоматически: миграции 000021/000022/000025/000026/000032/000033/000036/000040 меняют форматы, ограничения, RLS или права, которые старый код может не поддерживать. Сначала проверь конфигурацию DATABASE_USER/DATABASE_SYSTEM_PASSWORD, наличие bible_system, стабильность STAFF_MFA_ENCRYPTION_KEY и STAFF_REFERRAL_HMAC_KEY, доступность Redis, readiness и логи старта. Предпочтительный путь — исправленная новая версия приложения и fix-forward.

Если требуется возврат к состоянию до релиза, восстанавливай БД и совместимую с ней версию приложения как согласованный комплект на отдельной среде. Не восстанавливай поверх текущей production-БД до проверки архива, ролей, grants и контрольных строк. Учитывай, что dump без WAL/PITR возвращает БД к моменту backup, а не к моменту сбоя; операции после backup могут потребовать отдельного согласованного восстановления.

### Что запрещено считать обычным rollback

- 000021 и 000022 явно объявлены необратимыми; их down завершается ошибкой, чтобы не возвращать небезопасные/неподдерживаемые referral-коды.
- 000040 down явно запрещён: удаление HMAC-столбца потеряет возможность проверять сохранённые старые Telegram-ссылки.
- 000025 down отключает FORCE RLS и политики.
- 000026 down намеренно не расширяет привилегии runtime.
- 000036 down намеренно сохраняет безопасную роль-ориентированную проверку и не возвращает user-GUC bypass.
- Для остальных миграций наличие down-файла не означает, что откат безопасен после появления новых записей. Перед любым экспериментом с down используй только отдельную копию БД и ревью SQL; production recovery по умолчанию — restore на отдельный экземпляр или исправление вперёд.

## 8. Критерии успешного завершения

Релиз считается завершённым только когда одновременно выполнены все пункты:
- schema_migrations показывает version=41 и dirty=false;
- роли, членство, RLS и ACL соответствуют ожидаемым значениям;
- контрольные запросы целостности возвращают 0;
- legacy plaintext referral-коды преобразованы; постоянный HMAC-ключ защищён и не менялся;
- новые индексы существуют и indisvalid=true;
- backend и frontend healthy, backend readiness и публичный HTTPS endpoint работают;
- прошли функциональные тесты staff MFA, referral, student scope, Telegram dedup, audit и notifications;
- backup до релиза сохранён и доступен для восстановления;
- релизный commit, версия образов, вывод миграции и итоговый checklist сохранены в закрытом change record без секретов и персональных данных.

CI green и заполненный checklist сами по себе не доказывают, что production backup можно восстановить на VPS. До staging-репетиции на свежей копии production и подтверждённого restore drill система не должна считаться проверенной для public production.
