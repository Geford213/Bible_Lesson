# PostgreSQL: разделение учётных записей

Compose использует три отдельные роли:

| Роль | Назначение | Права |
|---|---|---|
| `bible_app` | исходная административная роль образа PostgreSQL | суперпользователь; используется только при инициализации/настройке |
| `bible_runtime` | backend приложения | `SELECT`, `INSERT`, `UPDATE`, `DELETE` на прикладных таблицах, кроме служебного `schema_migrations`; `USAGE/SELECT` на последовательностях; без DDL и управления ролями |
| `bible_migrator` | `golang-migrate` | владелец прикладной БД, схемы `public` и её объектов; может применять миграции; не суперпользователь |

Backend не получает пароль `POSTGRES_PASSWORD`. Он подключается только как `bible_runtime`. Миграции запускаются как `bible_migrator`.

`public.schema_migrations` — служебный журнал `golang-migrate`. Он принадлежит `bible_migrator`; у `bible_runtime` нет прав на таблицу или её столбцы. Bootstrap удаляет старые table-level и column-level ACL runtime-роли, а также старые глобальные и schema-specific default privileges перед созданием журнала на чистой установке. После создания журнала default privileges выдают CRUD только новым таблицам миграций, поэтому обычные прикладные таблицы продолжают быть доступны backend.

## Настройка

В `.env` задай независимые длинные случайные значения для:

- `POSTGRES_PASSWORD` — административная учётная запись;
- `DATABASE_PASSWORD` — `bible_runtime`;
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

2. Обнови проект и `.env` с тремя разными паролями.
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

Сервис `db-roles` выполняется после готовности PostgreSQL. Он идемпотентно создаёт/обновляет роли, передаёт `bible_migrator` владение всеми не принадлежащими расширениям объектами схемы `public` независимо от их прежнего владельца и выдаёт `bible_runtime` необходимые права на прикладные таблицы. Это также исправляет объекты, ранее созданные от имени `bible_runtime`, `postgres` или другой исторической роли. SQL-скрипт не удаляет таблицы и строки; для объектов расширений владение не меняется. Если роль исходного администратора не совпадает с `POSTGRES_USER` в `.env`, остановись и сначала восстанови правильные учётные данные — не пытайся запускать provisioning наугад.

## Регрессионная проверка PostgreSQL ACL

Из корня репозитория выполни:

```bash
bash backend/db/bootstrap/tests/postgres_roles_regression.sh
```

Скрипт запускает изолированный временный PostgreSQL 18 и проверяет существующий журнал с прежними широкими ACL, чистую установку без журнала, повторный bootstrap, владельца таблиц, запрет table-level и column-level привилегий для runtime, а также реальный CRUD и sequence access на новых таблицах миграций. Требуется установленный и запущенный Docker; данные текущих контейнеров и volume проекта не затрагиваются.

В CI также проверяется существующая БД с заранее созданным журналом миграций: bootstrap выполняется до миграций, затем проверяется владение legacy-объектами и работа runtime-роли.


В Go integration tests также есть `TestRuntimeRoleCannotAccessMigrationLedgerAndKeepsApplicationCRUD`: он проверяет владение журналом, отсутствие table-level и column-level ACL у runtime-роли, реальные отказы `SELECT/INSERT/UPDATE/DELETE` на журнале и обычный CRUD/sequence access на прикладной таблице.
