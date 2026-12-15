# Production deployment checklist

Документ описывает подготовку одного VPS к production-развёртыванию. Сначала репетируй процедуру на отдельной staging-копии. Не используй down -v, volume rm, system prune --volumes, SQL DROP или migration down для обычного обновления.

## 1. Секреты и .env

1. Создай локальный файл окружения из шаблона и закрой права:

       umask 077
       cp .env.example .env
       chmod 600 .env

2. Сгенерируй независимые значения для POSTGRES_PASSWORD, DATABASE_PASSWORD, MIGRATIONS_PASSWORD и REDIS_PASSWORD (каждое — отдельное значение):

       openssl rand -hex 32

   Для STAFF_MFA_ENCRYPTION_KEY один раз сгенерируй Base64-ключ ровно из 32 случайных байтов:

       openssl rand -base64 32

   Вставь значения в защищённый .env. Не используй демонстрационные значения из .env.example. Не добавляй реальные секреты в Git, CI artifacts, тикеты, историю shell, логи или снимки экрана.

3. Стабильность MFA-ключа: STAFF_MFA_ENCRYPTION_KEY должен оставаться тем же самым после перезапуска, обновления контейнеров и переноса VPS. Не генерируй новый ключ при каждом релизе. Сделай защищённую отдельную копию ключа: без него сохранённые TOTP-секреты в PostgreSQL нельзя расшифровать. Ротация требует отдельной процедуры, а не простой замены переменной.

4. Сохрани правильную конфигурацию PostgreSQL:
   - POSTGRES_USER и POSTGRES_PASSWORD должны соответствовать административной роли, созданной при первой инициализации текущего volume. Не меняй их наугад для уже существующей БД.
   - Backend подключается как DATABASE_USER=bible_runtime; миграции — как bible_migrator.
   - DATABASE_PASSWORD, MIGRATIONS_PASSWORD и POSTGRES_PASSWORD должны быть разными.
   - Если пароль мигратора содержит URI-символы, используй percent-encoded MIGRATIONS_DATABASE_URL; проще выбрать случайный hex-пароль.
   - Укажи действующий BOOTSTRAP_ADMIN_EMAIL. При пустом BOOTSTRAP_ADMIN_PASSWORD первый запуск создаёт случайный пароль и до фиксации учётной записи сохраняет его в отдельный persistent volume `bootstrap_admin_secret` с закрытыми правами. После старта backend один раз выполни в приватном терминале `docker compose run --rm --no-deps backend bootstrap-admin-password-once`: команда покажет пароль и удалит файл. Не перенаправляй её вывод в логи/CI artifacts; сразу сохрани пароль в менеджере паролей и войди. Если задаёшь BOOTSTRAP_ADMIN_PASSWORD через защищённый secret store, backend не пишет его в файл или логи. В обоих случаях первоначальный пароль обязательно сменяется, MFA остаётся обязательной. Если безопасный путь выдачи сгенерированного пароля не настроен или недоступен, bootstrap завершается ошибкой до создания аккаунта. Если активный администратор уже есть, bootstrap пропускает создание и пароль не меняет. Если администраторская роль назначалась ранее, но активных администраторов нет (учётная запись отключена или роль отозвана), backend завершает запуск с ошибкой и не создаёт замену автоматически; восстановление выполняется только уполномоченным оператором с аудитом.
   - Заполни TELEGRAM_BOT_TOKEN токеном из @BotFather и TELEGRAM_WEBAPP_URL абсолютным публичным HTTPS URL Mini App. Приложение отклоняет не-HTTPS URL.
   - TRUSTED_UPSTREAM_PROXY_CIDR относится только к непосредственному proxy peer, который подключается к frontend Nginx. Значение по умолчанию 172.30.250.1/32 соответствует gateway app_net в шаблоне Compose; его всё равно нужно проверить на staging по фактическому source IP.
   - TRUSTED_PROXY_CIDRS — отдельный список непосредственных proxy peer, которые backend видит в RemoteAddr. В текущей схеме это IP контейнера frontend Nginx на app_net, а не gateway внешнего TLS proxy. После первого запуска получи IP командой `docker inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$(docker compose ps -q frontend)"`, укажи в .env только этот адрес как `IP/32` (или `IP/128` для IPv6) и пересоздай backend. Backend принимает X-Real-IP только от этого адреса; пустое значение безопасно и означает, что X-Real-IP игнорируется. Не указывай подсеть app_net целиком, gateway или адрес, который не подтвердился через docker inspect.

## 2. Периметр, TLS и Telegram Mini App

Compose публикует frontend, backend и PostgreSQL только на 127.0.0.1; Redis не публикуется на host port. Публичный трафик должен попадать только в TLS reverse proxy на VPS, который отправляет запросы на http://127.0.0.1:8081. Не публикуй 5432, 6379, 8080 или 8081 во внешнюю сеть.

На VPS:
- Открой firewall только для TCP 80/443 и SSH (SSH лучше ограничить доверенным IP и ключевой аутентификацией). Не создавай публичных правил для внутренних портов Compose.
- Настрой выпуск и автоматическое обновление действительного TLS-сертификата. HTTP направляй редиректом на HTTPS; включи HSTS после проверки HTTPS для hostname (например, max-age=31536000; не включай includeSubDomains, пока не проверены все поддомены).
- Host reverse proxy должен устанавливать Host, добавлять адрес фактического клиента в X-Forwarded-For ($proxy_add_x_forwarded_for) и передавать ровно одно значение X-Forwarded-Proto ($scheme: http или https). Не передавай без проверки произвольный клиентский X-Forwarded-For; прокси должен быть единственным путём доступа к приложению. Внутренний Nginx проверяет непосредственный IP прокси по TRUSTED_UPSTREAM_PROXY_CIDR: только для такого peer он сохраняет http/https из X-Forwarded-Proto; для всех остальных передаёт backend значение untrusted. Backend сравнивает Origin с публичной схемой, Host и эффективным портом и отклоняет отсутствующую/неоднозначную схему.
- Путь staff API: внешний TLS proxy на хосте → 127.0.0.1:8081 → frontend Nginx → backend:8080 по app_net. Frontend Nginx перезаписывает X-Real-IP значением $remote_addr после своей upstream-проверки. Backend принимает этот заголовок только когда RemoteAddr относится к TRUSTED_PROXY_CIDRS; X-Forwarded-For на стороне Go не используется. При пустом TRUSTED_PROXY_CIDRS backend использует фактический адрес соединения (это безопасно, но все пользователи за Nginx будут попадать в один IP bucket лимитера).
- Включи WebSocket Upgrade/Connection headers и достаточно длинный read timeout для /api/v1/staff/conversations/events. Внутренний Nginx слушает HTTP только внутри Docker; он не заменяет публичный TLS reverse proxy.
- Не отключай Secure cookies. Production backend устанавливает Secure cookies независимо от внутреннего HTTP-соединения. API использует same-origin proxy; широкие CORS-разрешения не нужны.
- Telegram Mini App должен открываться по публичному HTTPS адресу из TELEGRAM_WEBAPP_URL. Проверь открытие из Telegram на реальном домене, корректность cookie и возврат к боту.

Перед реальным запуском проверь снаружи, что доступны только 80/443/SSH, а прямые обращения к внутренним портам не обходят reverse proxy.

## 3. Сети и контейнеры

- app_net предназначена для frontend/backend и edge proxy; data_net имеет internal: true и содержит только PostgreSQL, Redis, настройку ролей/миграции и backend. Frontend не подключён к data_net и не должен напрямую обращаться к PostgreSQL/Redis.
- При конфликте с маршрутом VPS/VPN поменяй обе переменные subnet/gateway соответствующей Docker-сети согласованно. Проверь, что TRUSTED_UPSTREAM_PROXY_CIDR указывает на реальный адрес proxy.
- Backend работает как non-root distroless, с read-only root filesystem, без Linux capabilities и с no-new-privileges. Frontend использует unprivileged Nginx (UID 101), порт 8080 внутри контейнера, read-only root filesystem и временный /tmp. Redis ограничен паролем, внутренней сетью, памятью и политикой noeviction.
- PostgreSQL и Redis используют именованные volumes. Не удаляй postgres_data или redis_data; обычный restart и пересоздание контейнера не должны удалять volumes. Redis пишет AOF с appendfsync everysec; после аварийного отключения возможна потеря последних записей примерно за секунду, поэтому Redis не заменяет резервную копию PostgreSQL.

## 4. Первый запуск и обновления

Сначала проверь конфигурацию (не публикуй вывод с секретами в лог):

       docker compose config --quiet
       docker compose up -d postgres redis
       docker compose up -d db-roles
       docker compose logs --tail=100 db-roles
       docker compose --profile tools run --rm migrate
       docker compose up --build -d
       docker compose ps

Не запускай API до успешного завершения role bootstrap и миграций. Backend readiness healthcheck проверяет PostgreSQL и Redis; frontend healthcheck идёт через backend readiness. Compose ждёт healthy backend перед запуском frontend.

Для последующих релизов сначала сделай и проверь резервную копию, затем обнови код, выполни необходимые миграции отдельной командой и пересоздай только сервисы приложения. Не используй docker compose down -v. Не запускай migration down в production. Проверь up-миграции на staging с актуальной копией данных перед обновлением.

## 5. Backup PostgreSQL

Храни резервные копии вне репозитория и вне Docker volumes, в каталоге с ограниченным доступом и на отдельном зашифрованном носителе/хранилище. Дамп содержит персональные данные учеников, ответы, переписку и данные аутентификации. Команды рассчитаны на Bash на VPS; имя контейнера сервиса — postgres.

       umask 077
       install -d -m 700 /srv/bible-platform-backups
       stamp="$(date -u +%Y%m%dT%H%M%SZ)"
       backup="/srv/bible-platform-backups/bible-platform-$stamp.dump"

       docker compose exec -T postgres sh -c \
         'pg_dump -U "$POSTGRES_USER" --format=custom --no-owner --no-privileges "$POSTGRES_DB"' \
         > "$backup"

       test -s "$backup"
       docker compose exec -T postgres pg_restore --list < "$backup" > /dev/null
       sha256sum "$backup" > "$backup.sha256"
       sha256sum -c "$backup.sha256"
       chmod 600 "$backup" "$backup.sha256"

Проверь код завершения, ненулевой размер, успешное чтение оглавления pg_restore --list и совпадение checksum. Дополнительно перенеси копию за пределы VPS; checksum подтверждает неизменность файла, но не гарантирует, что данные можно восстановить.

Секреты сохраняй отдельно от дампа: .env или equivalent secret store, MFA encryption key, токены Telegram/Telegraph, пароли ролей и сертификаты/ключи TLS. Шифруй копии секретов и храни автономную копию ключа MFA. Не помещай их в Git или публичный backup bucket.

## 6. Проверка восстановления без перезаписи production

Репетируй восстановление на отдельной staging-копии или в новой пустой базе внутри отдельного тестового экземпляра PostgreSQL. Не восстанавливай поверх рабочей БД и не используй --clean, --if-exists, DROP DATABASE или удаление существующего volume.

На staging сначала должны быть созданы роли bible_migrator и bible_runtime с staging-паролями. Затем создай пустую временную БД и восстанови дамп:

       docker compose exec -T postgres sh -c \
         'createdb -U "$POSTGRES_USER" --owner=bible_migrator bible_platform_restore_check'

       docker compose exec -T postgres sh -c \
         'pg_restore -U "$POSTGRES_USER" --role=bible_migrator --dbname=bible_platform_restore_check --no-owner --no-privileges --exit-on-error' \
         < "$backup"

После восстановления проверь наличие таблиц, число строк в ключевых таблицах (students, staff_accounts, course_enrollments, conversation_messages, staff_mfa_recovery_codes), последнюю migration version, возможность открыть приложение в изолированном staging и прохождение smoke/integration tests. Проверь, что неизменённый STAFF_MFA_ENCRYPTION_KEY расшифровывает существующие TOTP-секреты и что сотрудник может войти с TOTP или recovery code. Сравни контрольные количества строк с исходной БД на момент снимка.

Восстановление считается проверенным только после успешного pg_restore, SQL-проверок и входа в staging. В рамках этой процедуры не удаляй временную БД/volume; дальнейшую утилизацию выполняй отдельно после согласования и проверки имени ресурса.

## 7. Что проверить перед открытием пользователям

- [ ] .env защищён правами файловой системы; все пароли уникальны и не являются шаблонными.
- [ ] STAFF_MFA_ENCRYPTION_KEY совпадает с защищённой копией и переживает перезапуск backend.
- [ ] bible_runtime не суперпользователь, не владеет схемой и не может выполнять DDL; bible_migrator — штатная роль для миграций.
- [ ] Все up-миграции 000001–000020 применены и проверены на чистой/upgrade staging БД; нет dirty migration state.
- [ ] Все контейнеры healthy; frontend не подключён к data_net; порты PostgreSQL/Redis/backend не опубликованы наружу.
- [ ] Публичный HTTPS, HSTS, firewall, upstream proxy CIDR, forwarded headers, WebSocket и Mini App URL проверены снаружи.
- [ ] Backup успешно восстановлен в отдельной БД/среде; проверены checksum, MFA и основные данные.
- [ ] GitHub Actions завершили успешно CI, миграционные регрессии, Go race/vet/vuln checks, frontend typecheck/build/npm audit и edge security checks.
- [ ] Проведён независимый тест безопасности на staging и настроен мониторинг диска, памяти, контейнеров, ошибок backend и срока TLS-сертификата.

Наличие инструкции и успешный CI не заменяют проверки реального VPS. До выполнения внешних проверок и репетиции восстановления проект следует считать подготовленным к staging, но не подтверждённым для public production.
