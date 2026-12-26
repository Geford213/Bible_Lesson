# PostgreSQL: разделение учётных записей

Compose provisionирует отдельные логины PostgreSQL. Backend открывает четыре изолированных пула:

| Роль | Пул | Назначение | Права |
|---|---|---|
| `bible_app` | - | исходная административная роль образа PostgreSQL | суперпользователь; используется только при инициализации/настройке |
| `bible_runtime` | Runtime | текущие пользовательские операции backend | `SELECT`, `INSERT`, `UPDATE` на прикладных таблицах; `DELETE` только для отдельных разрешённых операций; без DDL и `BYPASSRLS` |
| `bible_staff` | Staff | новый отдельный staff login | `LOGIN NOINHERIT NOBYPASSRLS`; без членства в других ролях; доступ к данным выдаётся по explicit grants и RLS |
| `bible_worker` | Worker | новый отдельный background-worker login | `LOGIN NOINHERIT NOBYPASSRLS`; без членства в других ролях; доступ выдаётся минимальными grants |
| `bible_system` | System | временный compatibility login старых staff/worker операций | legacy `BYPASSRLS` роль; существующий пароль, атрибуты и членство bootstrap не меняет; runtime не должен наследовать system |
| `bible_migrator` | - | `golang-migrate` | владелец прикладной БД, схемы `public` и её объектов; может применять миграции; не суперпользователь |

Backend не получает пароль `POSTGRES_PASSWORD`. Пулы `Runtime`, `System`, `Staff` и `Worker` создаются на отдельных логинах; `System` остаётся временным compatibility path для ещё не переключённых workflows, а новые staff/worker операции пока не перенаправляются автоматически. `bible_staff` и `bible_worker` имеют только `CONNECT` и `USAGE` на `public`; table-level grants выдаются позднее отдельными миграциями. Миграция `000049` добавляет DB-side helpers для проверки signed context; приложение пока сохраняет legacy RLS path (подробности — в разделе о текущем статусе). Миграции запускаются как `bible_migrator`. `app.rls_system_access` больше не используется как признак доверенного доступа.

Сумма `MaxConns` всех четырёх пулов не превышает `DATABASE_MAX_CONNS`. При стандартном лимите 10 распределение: Runtime=5, System=3, Staff=1, Worker=1. Значение `DATABASE_MAX_CONNS` должно быть не меньше 4. `DATABASE_MIN_CONNS` распределяется по доступным слотам в порядке Runtime, System, Staff, Worker.

`public.schema_migrations` — служебный журнал `golang-migrate`. Он принадлежит `bible_migrator`; у `bible_runtime` нет прав на таблицу или её столбцы. Bootstrap удаляет старые table-level и column-level ACL runtime-роли, а также старые глобальные и schema-specific default privileges. Будущие таблицы и последовательности не получают доступ runtime автоматически: необходимые права выдаются явными миграциями.

## Ограничение DML и новые миграции

Миграция `000026_runtime_dml_least_privilege` убирает `DELETE` у runtime-роли по умолчанию. Он оставлен только для таблиц, которые приложение действительно очищает или заменяет: `question_options`, `question_criteria`, `question_common_mistakes`, `question_bible_passages`, `bible_passages`, `student_answer_options`, `staff_mfa_challenges`, `staff_mfa_recovery_codes` и `staff_telegram_link_tokens`.

Дополнительные ограничения:
- `staff_roles`: только чтение; роли создаются и меняются миграциями. Первоначальная регистрация администратора сериализуется транзакционной advisory-блокировкой PostgreSQL, поэтому runtime не нужен `UPDATE` на эту таблицу.
- `audit_events`: чтение и добавление; изменение и удаление истории запрещены.
- `staff_accounts`, `staff_role_assignments`, `staff_sessions`: удаление запрещено.
- `staff_mfa_recovery_codes` и `student_answer_options`: обновление запрещено; приложение заменяет эти записи через удаление и вставку.

Bootstrap больше не раздаёт автоматические DML-права объектам будущих миграций. Это сделано намеренно: новая таблица или последовательность недоступна backend до явного `GRANT`. Для новой миграции добавляй только необходимые права, например:

```sql
GRANT SELECT, INSERT, UPDATE ON TABLE public.new_feature_table TO bible_runtime;
GRANT USAGE ON SEQUENCE public.new_feature_table_id_seq TO bible_runtime;
-- Добавляй DELETE только при наличии конкретной операции удаления.
```

Миграция `000026` раздаёт необходимые права уже существующим объектам; новые миграции после неё должны продолжать этот принцип. Регрессионный Go-тест проверяет запрет неразрешённых операций, отсутствие неявных прав на новую таблицу, невозможность включить старый системный GUC из runtime-сессии и разделение доступа между двумя пулами.

## Настройка

В `.env` задай независимые длинные случайные значения для:

- `POSTGRES_PASSWORD` — административная учётная запись;
- `DATABASE_PASSWORD` — `bible_runtime`;
- `DATABASE_SYSTEM_PASSWORD` — текущий пароль legacy `bible_system`; на существующей БД он должен совпадать с уже сохранённым паролем, потому что bootstrap его не меняет;
- `STAFF_DATABASE_PASSWORD` — `bible_staff`;
- `WORKER_DATABASE_PASSWORD` — `bible_worker`;
- `MIGRATIONS_PASSWORD` — `bible_migrator`;
- `RLS_CONTEXT_KEY_ID` и `RLS_CONTEXT_SIGNING_KEY_HEX` — key ID и не менее 32 случайных байт HMAC-ключа в hex;
- `DATABASE_MAX_CONNS` — общий верхний предел соединений четырёх пулов, минимум 4; по умолчанию 10.

Для пароля мигратора, который входит в URI подключения, используй URI-safe пароль (буквы/цифры, `_`, `-`) либо задай `MIGRATIONS_DATABASE_URL` с percent-encoded паролем.

Для подписанного RLS-контекста задай `RLS_CONTEXT_KEY_ID` и `RLS_CONTEXT_SIGNING_KEY_HEX`. Сгенерируй ключ командой `openssl rand -hex 32`; используй не менее 32 случайных байт. Не помещай этот секрет в Git или логи. Проверочная копия хранится в `rls_private`; резервные копии БД содержат её, поэтому резервные копии должны быть зашифрованы и иметь ограниченный доступ. Секрет приложения и строка в таблице `rls_private.rls_context_signing_keys` должны соответствовать одному key ID и одному материалу ключа.

**Для существующего Docker volume не меняй `POSTGRES_USER` и `POSTGRES_PASSWORD` наугад.** Они должны совпадать с исходной административной учётной записью volume. Простая смена этих переменных не меняет уже созданные PostgreSQL-роли.

## Применение к существующей базе

1. Сделай проверенную резервную копию. Сохраняй её **за пределами репозитория**: дамп содержит персональные данные учеников, переписки, ответы и хеши паролей. Пример из корня проекта для Bash/Git Bash:

   ```bash
   umask 077
   mkdir -p ../bible-platform-backups
   chmod 700 ../bible-platform-backups
   docker compose exec -T postgres sh -c 'pg_dump -U "$POSTGRES_USER" "$POSTGRES_DB"' > "../bible-platform-backups/postgres-before-role-split-$(date +%Y%m%d-%H%M%S).sql"
   ```

   Не создавай дамп в корне проекта и не добавляй его в Git. `.gitignore` дополнительно игнорирует SQL-файлы экспорта, сохраняя исходные миграции, bootstrap SQL и тестовые SQL-фикстуры.

2. Обнови проект и `.env` с отдельными значениями `POSTGRES_PASSWORD`, `DATABASE_PASSWORD`, `DATABASE_SYSTEM_PASSWORD`, `STAFF_DATABASE_PASSWORD`, `WORKER_DATABASE_PASSWORD` и `MIGRATIONS_PASSWORD`, а также с ключом `RLS_CONTEXT_SIGNING_KEY_HEX`.
3. Запусти PostgreSQL и настройку ролей:

   ```bash
   docker compose up -d postgres db-roles
   docker compose logs db-roles
   ```

4. Примени неприменённые миграции отдельной командой:

   ```bash
   docker compose --profile tools run --rm migrate
   ```

5. Запусти приложение:

   ```bash
   docker compose up --build -d
   ```

Сервис `db-roles` выполняется после готовности PostgreSQL. Он идемпотентно создаёт/обновляет роли `bible_runtime`, `bible_migrator`, `bible_staff` и `bible_worker`; `bible_staff` и `bible_worker` имеют `NOINHERIT NOBYPASSRLS` и не получают blanket table grants. Если `bible_system` отсутствует, bootstrap создаёт legacy compatibility login; если он уже существует, не меняет пароль, атрибуты или membership и сохраняет ранее эффективные database privileges при отзыве ACL у `PUBLIC`. Скрипт передаёт `bible_migrator` владение всеми не принадлежащими расширениям объектами схемы `public` независимо от их прежнего владельца и выдаёт `bible_runtime` необходимые права на прикладные таблицы. Это также исправляет объекты, ранее созданные от имени `bible_runtime`, `postgres` или другой исторической роли. SQL-скрипт не удаляет таблицы и строки; для объектов расширений владение не меняется. Если роль исходного администратора не совпадает с `POSTGRES_USER` в `.env`, остановись и сначала восстанови правильные учётные данные — не пытайся запускать provisioning наугад.

## Регрессионная проверка PostgreSQL ACL

Из корня репозитория выполни:

```bash
bash backend/db/bootstrap/tests/postgres_roles_regression.sh
```

Скрипт запускает изолированный временный PostgreSQL 18 и проверяет существующий журнал с прежними широкими ACL, чистую установку без журнала, повторный bootstrap, владельца таблиц, запрет table-level и column-level привилегий для runtime и отсутствие неявных привилегий на таблицах, созданных после bootstrap. Требуется установленный и запущенный Docker; данные текущих контейнеров и volume проекта не затрагиваются.

В CI также проверяется существующая БД с заранее созданным журналом миграций: bootstrap выполняется до миграций, затем проверяется владение legacy-объектами и работа runtime-роли.


В Go integration tests также есть `TestRuntimeRoleCannotAccessMigrationLedgerAndKeepsApplicationCRUD`: он проверяет владение журналом, отсутствие table-level и column-level ACL у runtime-роли, реальные отказы на журнале, разрешённые и запрещённые операции на критических таблицах, отсутствие автоматических прав на новые таблицы и работоспособность после явной выдачи разрешений миграцией.


## Текущий статус Signed RLS и ограничения cutover

Миграция `000049_signed_rls_context` устанавливает инфраструктуру проверки HMAC на стороне PostgreSQL (`rls_private`, таблицу verification keys и `SECURITY DEFINER` helpers); Go-пакет `platform/rlscontext` содержит Signer. Это **инфраструктура проверки**, а не завершённый переход приложения на signed context.

На текущем этапе Signer не подключён к `TransactionRunner`, Student Unit of Work и репозиториям. Существующий legacy RLS path продолжает работать; старые настройки `app.rls_student_id` и `app.rls_telegram_id` и существующие RLS policies не отключены и не заменены. Поэтому нельзя считать, что все запросы уже используют подписанный контекст. Production cutover требует отдельной интеграционной задачи: создание claims внутри той же транзакции, установка payload/signature через transaction-local settings и миграция policies/запросов с сохранением совместимости.

## Signed RLS context verification key

Миграция `000049_signed_rls_context` создаёт закрытую таблицу проверки HMAC. После применения миграций установи ключ отдельно, подключившись напрямую как `bible_migrator`. Это отдельный шаг: роль provisioning запускается до миграций, поэтому она не должна пытаться записывать ключ до появления таблицы.

```bash
docker compose --profile tools run --rm rls-context-key-seed
```

Отдельный one-shot сервис `rls-context-key-seed` получает `RLS_CONTEXT_KEY_ID` и `RLS_CONTEXT_SIGNING_KEY_HEX` через environment. Он включён только в профиль `tools` и зависит от успешного завершения `migrate`, поэтому обычный `docker compose up` ключ не заполняет. Сам SQL-скрипт дополнительно требует чистую migration 000049 и прямую сессию `bible_migrator`; секрет читается через `\getenv`, не попадает в аргументы SQL-команды и не выводится в логи. Повторный запуск с тем же ID и тем же ключом безопасен; попытка заменить материал уже существующего ID завершится ошибкой. Для ротации добавь новый ID и новый ключ, сохрани старый ключ для проверки уже выданных контекстов, затем после истечения их TTL установи `verify_until` у старого ключа и удали его отдельным контролируемым изменением.

`bible_system` остаётся временным compatibility login. Если роль уже существует, bootstrap не меняет её пароль, атрибуты или membership. При отзыве database ACL у `PUBLIC` скрипт восстанавливает ранее эффективные database privileges этой роли, чтобы не ухудшить старую интеграцию.