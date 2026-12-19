# PostgreSQL: разделение учётных записей

Compose использует три отдельные роли:

| Роль | Назначение | Права |
|---|---|---|
| `bible_app` | исходная административная роль образа PostgreSQL | суперпользователь; используется только при инициализации/настройке |
| `bible_runtime` | пользовательские операции backend | `SELECT`, `INSERT`, `UPDATE` на прикладных таблицах; `DELETE` только на таблицах, где он нужен конкретной операции; `USAGE` на последовательностях; без DDL и `BYPASSRLS` |
| `bible_system` | доверенные операции сотрудников и фоновые задачи | отдельный LOGIN, не суперпользователь, `BYPASSRLS`; наследует DML-права `bible_runtime`, но runtime не наследует system; без доступа к `schema_migrations` |
| `bible_migrator` | `golang-migrate` | владелец прикладной БД, схемы `public` и её объектов; может применять миграции; не суперпользователь |

Backend не получает пароль `POSTGRES_PASSWORD`. Ученические операции выполняются через `bible_runtime` с RLS-контекстом; доверенные staff/admin и фоновые операции — через отдельный `bible_system`. Миграции запускаются как `bible_migrator`. `app.rls_system_access` больше не используется как признак доверенного доступа.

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
- `DATABASE_SYSTEM_PASSWORD` — отдельный пароль `bible_system`, отличный от `DATABASE_PASSWORD`;
- `MIGRATIONS_PASSWORD` — `bible_migrator`.

Для пароля мигратора, который входит в URI подключения, используй URI-safe пароль (буквы/цифры, `_`, `-`) либо задай `MIGRATIONS_DATABASE_URL` с percent-encoded паролем.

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

2. Обнови проект и `.env` с четырьмя разными паролями: `POSTGRES_PASSWORD`, `DATABASE_PASSWORD`, `DATABASE_SYSTEM_PASSWORD` и `MIGRATIONS_PASSWORD`.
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

Сервис `db-roles` выполняется после готовности PostgreSQL. Он идемпотентно создаёт/обновляет роли `bible_runtime`, `bible_system` и `bible_migrator`, задаёт однонаправленное членство `bible_system` в `bible_runtime`, передаёт `bible_migrator` владение всеми не принадлежащими расширениям объектами схемы `public` независимо от их прежнего владельца и выдаёт `bible_runtime` необходимые права на прикладные таблицы. Это также исправляет объекты, ранее созданные от имени `bible_runtime`, `postgres` или другой исторической роли. SQL-скрипт не удаляет таблицы и строки; для объектов расширений владение не меняется. Если роль исходного администратора не совпадает с `POSTGRES_USER` в `.env`, остановись и сначала восстанови правильные учётные данные — не пытайся запускать provisioning наугад.

## Регрессионная проверка PostgreSQL ACL

Из корня репозитория выполни:

```bash
bash backend/db/bootstrap/tests/postgres_roles_regression.sh
```

Скрипт запускает изолированный временный PostgreSQL 18 и проверяет существующий журнал с прежними широкими ACL, чистую установку без журнала, повторный bootstrap, владельца таблиц, запрет table-level и column-level привилегий для runtime и отсутствие неявных привилегий на таблицах, созданных после bootstrap. Требуется установленный и запущенный Docker; данные текущих контейнеров и volume проекта не затрагиваются.

В CI также проверяется существующая БД с заранее созданным журналом миграций: bootstrap выполняется до миграций, затем проверяется владение legacy-объектами и работа runtime-роли.


В Go integration tests также есть `TestRuntimeRoleCannotAccessMigrationLedgerAndKeepsApplicationCRUD`: он проверяет владение журналом, отсутствие table-level и column-level ACL у runtime-роли, реальные отказы на журнале, разрешённые и запрещённые операции на критических таблицах, отсутствие автоматических прав на новые таблицы и работоспособность после явной выдачи разрешений миграцией.
