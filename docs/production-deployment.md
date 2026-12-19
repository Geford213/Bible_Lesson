# Production deployment checklist

Документ описывает подготовку одного VPS к production-развёртыванию. Сначала репетируй процедуру на отдельной staging-копии. Не используй down -v, volume rm, system prune --volumes, SQL DROP или migration down для обычного обновления.

## 1. Секреты и .env

1. Создай локальный файл окружения из шаблона и закрой права:

       umask 077
       cp .env.example .env
       chmod 600 .env

2. Сгенерируй независимые значения для POSTGRES_PASSWORD, DATABASE_PASSWORD, DATABASE_SYSTEM_PASSWORD, MIGRATIONS_PASSWORD и REDIS_PASSWORD (каждое — отдельное значение):

       openssl rand -hex 32

   Для STAFF_MFA_ENCRYPTION_KEY один раз сгенерируй Base64-ключ ровно из 32 случайных байтов:

       openssl rand -base64 32

   Вставь значения в защищённый .env. Не используй демонстрационные значения из .env.example. Не добавляй реальные секреты в Git, CI artifacts, тикеты, историю shell, логи или снимки экрана.

3. Стабильность MFA-ключа: STAFF_MFA_ENCRYPTION_KEY должен оставаться тем же самым после перезапуска, обновления контейнеров и переноса VPS. Не генерируй новый ключ при каждом релизе. Сделай защищённую отдельную копию ключа: без него сохранённые TOTP-секреты в PostgreSQL нельзя расшифровать. Ротация требует отдельной процедуры, а не простой замены переменной.

4. Стабильность HMAC реферальных ссылок: STAFF_REFERRAL_HMAC_KEY должен оставаться неизменным после первого запуска новой версии. При старте backend переносит сохранённые старые legacy-ссылки из plaintext в HMAC-SHA256 и очищает исходное поле в той же транзакции. Старые Telegram-ссылки продолжают работать через HMAC-проверку. Потеря или замена ключа сделает все уже преобразованные старые ссылки недействительными; сохрани этот ключ отдельно и не ротируй его без специальной процедуры.

5. MFA- и HMAC-ключи должны быть различными; приложение завершает запуск, если они совпадают.

6. Сохрани правильную конфигурацию PostgreSQL:
   - POSTGRES_USER и POSTGRES_PASSWORD должны соответствовать административной роли, созданной при первой инициализации текущего volume. Не меняй их наугад для уже существующей БД.
   - Ученические операции backend подключаются как DATABASE_USER=bible_runtime; доверенные операции сотрудников и фоновые задачи — как bible_system через DATABASE_SYSTEM_PASSWORD; миграции — как bible_migrator.
   - DATABASE_PASSWORD, DATABASE_SYSTEM_PASSWORD, MIGRATIONS_PASSWORD и POSTGRES_PASSWORD должны быть разными.
   - Если пароль мигратора содержит URI-символы, используй percent-encoded MIGRATIONS_DATABASE_URL; проще выбрать случайный hex-пароль.
   - Укажи действующий BOOTSTRAP_ADMIN_EMAIL. При пустом BOOTSTRAP_ADMIN_PASSWORD первый запуск создаёт случайный пароль и до фиксации учётной записи сохраняет его в отдельный persistent volume `bootstrap_admin_secret` с закрытыми правами. После старта backend один раз выполни в приватном терминале `docker compose run --rm --no-deps backend bootstrap-admin-password-once`: команда покажет пароль и удалит файл. Не перенаправляй её вывод в логи/CI artifacts; сразу сохрани пароль в менеджере паролей и войди. Если задаёшь BOOTSTRAP_ADMIN_PASSWORD через защищённый secret store, backend не пишет его в файл или логи. В обоих случаях первоначальный пароль обязательно сменяется, MFA остаётся обязательной. Если безопасный путь выдачи сгенерированного пароля не настроен или недоступен, bootstrap завершается ошибкой до создания аккаунта. Если активный администратор уже есть, bootstrap пропускает создание и пароль не меняет. Если администраторская роль назначалась ранее, но активных администраторов нет (учётная запись отключена или роль отозвана), backend завершает запуск с ошибкой и не создаёт замену автоматически; восстановление выполняется только уполномоченным оператором с аудитом.
   - Заполни TELEGRAM_BOT_TOKEN токеном из @BotFather и TELEGRAM_WEBAPP_URL абсолютным публичным HTTPS URL Mini App. Приложение отклоняет не-HTTPS URL.
   - DOCKER_FRONTEND_IPV4 задаёт статический IPv4 frontend Nginx в app_net. По умолчанию это 172.30.250.10; DOCKER_APP_SUBNET=172.30.250.0/24 и DOCKER_APP_GATEWAY=172.30.250.1 должны оставаться согласованными. Адрес frontend автоматически передаётся backend как TRUSTED_PROXY_CIDRS=172.30.250.10/32. Не нужно получать IP через docker inspect, вручную заполнять TRUSTED_PROXY_CIDRS или доверять всю подсеть. При изменении диапазона меняй subnet, gateway и frontend IP вместе; frontend IP должен находиться внутри subnet и не совпадать с gateway, network/broadcast address или адресом другого контейнера. app_net и data_net не должны пересекаться.
   - TRUSTED_UPSTREAM_PROXY_CIDR — это отдельный точный адрес непосредственного внешнего reverse proxy, который открывает соединение к frontend Nginx. Значение по умолчанию 172.30.250.1/32 подходит для типичного proxy на Docker-хосте, подключающегося к опубликованному localhost-порту; подтверди фактический source IP на staging. Если proxy расположен в другом контейнере/узле, укажи его фактический source IPv4 /32 или IPv6 /128. Никогда не используй 0.0.0.0/0, ::/0 или произвольную широкую сеть.

## 2. Периметр, TLS и Telegram Mini App

Compose публикует frontend, backend и PostgreSQL только на 127.0.0.1; Redis не публикуется на host port. Публичный трафик должен попадать только в TLS reverse proxy на VPS, который отправляет запросы на http://127.0.0.1:8081. Не публикуй 5432, 6379, 8080 или 8081 во внешнюю сеть.

На VPS:
- Открой firewall только для TCP 80/443 и SSH (SSH лучше ограничить доверенным IP и ключевой аутентификацией). Не создавай публичных правил для внутренних портов Compose.
- Настрой выпуск и автоматическое обновление действительного TLS-сертификата. HTTP направляй редиректом на HTTPS; включи HSTS после проверки HTTPS для hostname (например, max-age=31536000; не включай includeSubDomains, пока не проверены все поддомены).
- Host reverse proxy должен устанавливать Host, передавать X-Forwarded-Proto с публичной схемой и формировать X-Forwarded-For так, чтобы фактический адрес пользователя был последним адресом в цепочке (обычно `$proxy_add_x_forwarded_for`). Сам внешний proxy обязан быть единственным публичным путём к приложению и принимать client IP только из доверенной для него цепочки.
- Цепочка IP: **пользователь → внешний TLS reverse proxy → frontend Nginx → backend**. Внутренний Nginx доверяет X-Forwarded-For только от непосредственного peer из TRUSTED_UPSTREAM_PROXY_CIDR; при realip_recursive он выбирает клиентский адрес из проверенной цепочки. От недоверенного peer клиентские X-Forwarded-For не принимаются. Перед отправкой в backend Nginx перезаписывает X-Real-IP уже вычисленным $remote_addr и передаёт XFF только с тем же проверенным адресом.
- Backend принимает X-Real-IP лишь когда TCP RemoteAddr точно совпадает с DOCKER_FRONTEND_IPV4/32 из TRUSTED_PROXY_CIDRS. Самостоятельно переданные X-Real-IP и X-Forwarded-For от любого другого peer игнорируются; XFF на стороне Go вообще не используется. При прямом запросе без доверенного proxy backend использует фактический RemoteAddr.
- Внутренний Nginx сохраняет X-Forwarded-Proto только для непосредственного proxy peer из TRUSTED_UPSTREAM_PROXY_CIDR; для остальных передаёт backend значение untrusted. Backend сравнивает Origin с публичной схемой, Host и эффективным портом и отклоняет отсутствующую/неоднозначную схему.
- Включи WebSocket Upgrade/Connection headers и достаточно длинный read timeout для /api/v1/staff/conversations/events. Внутренний Nginx слушает HTTP только внутри Docker; он не заменяет публичный TLS reverse proxy.
- Не отключай Secure cookies. Production backend устанавливает Secure cookies независимо от внутреннего HTTP-соединения. API использует same-origin proxy; широкие CORS-разрешения не нужны.
- Telegram Mini App должен открываться по публичному HTTPS адресу из TELEGRAM_WEBAPP_URL. Проверь открытие из Telegram на реальном домене, корректность cookie и возврат к боту.

Перед реальным запуском проверь снаружи, что доступны только 80/443/SSH, а прямые обращения к внутренним портам не обходят reverse proxy.

## 3. Сети и контейнеры

- app_net предназначена для frontend/backend и edge proxy; data_net имеет internal: true и содержит только PostgreSQL, Redis, настройку ролей/миграции и backend. Frontend не подключён к data_net и не должен напрямую обращаться к PostgreSQL/Redis.
- При конфликте с маршрутом VPS/VPN меняй DOCKER_APP_SUBNET, DOCKER_APP_GATEWAY и DOCKER_FRONTEND_IPV4 согласованно; DOCKER_FRONTEND_IPV4 должен быть свободным адресом внутри app_net. Убедись, что app_net не пересекается с data_net и маршрутами VPS/VPN. Отдельно подтверди, что TRUSTED_UPSTREAM_PROXY_CIDR совпадает с непосредственным source IP внешнего proxy.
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

Для обновления существующей БД по миграциям 000021–000041 используй отдельный [production migration runbook](production-migrations-000021-000041.md). Важно: не запускай db-roles повторно как обычный шаг релиза — его bootstrap-скрипт может повторно выдать bible_runtime базовые права на все таблицы. В migration runbook описаны предварительные проверки, запуск migrate без зависимого db-roles, проверка версии/dirty, ACL/RLS и восстановление при сбое.

## 5. Backup PostgreSQL

Храни резервные копии вне репозитория и вне Docker volumes, в каталоге с ограниченным доступом и на отдельном зашифрованном носителе/хранилище. Дамп содержит персональные данные учеников, ответы, переписку и данные аутентификации. Команды рассчитаны на Bash на VPS; имя контейнера сервиса — postgres.

       umask 077
       install -d -m 700 /srv/bible-platform-backups
       stamp="$(date -u +%Y%m%dT%H%M%SZ)"
       backup="/srv/bible-platform-backups/bible-platform-$stamp.dump"

       docker compose exec -T postgres sh -c \
         'pg_dump -U "$POSTGRES_USER" --format=custom --no-owner "$POSTGRES_DB"' \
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

На staging сначала должны существовать роли bible_migrator, bible_runtime и bible_system с staging-паролями. Глобальные роли и их членство не входят в дамп pg_dump. На новом экземпляре PostgreSQL запусти одноразовую настройку db-roles с отдельными staging-паролями до восстановления; она создаёт роли на уровне кластера. Не запускай provisioning поверх уже восстановленной БД: он предназначен для начальной настройки и может изменить ACL.

Создай отдельную пустую временную БД, запрети доступ PUBLIC и выдай CONNECT только трём прикладным ролям:

       docker compose exec -T postgres sh -c \
         'createdb -U "$POSTGRES_USER" --owner=bible_migrator bible_platform_restore_check'

       docker compose exec -T postgres sh -c \
         'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -v ON_ERROR_STOP=1 \
           -c "REVOKE ALL PRIVILEGES ON DATABASE bible_platform_restore_check FROM PUBLIC" \
           -c "GRANT CONNECT ON DATABASE bible_platform_restore_check TO bible_runtime, bible_system, bible_migrator"'

Восстанови архив как bible_migrator с --no-owner, но **не** используй --no-privileges/--no-acl: ACL, выданные миграциями ролям runtime/system, должны вернуться из архива:

       docker compose exec -T postgres sh -c \
         'pg_restore -U "$POSTGRES_USER" --role=bible_migrator --dbname=bible_platform_restore_check --no-owner --exit-on-error' \
         < "$backup"

Затем явно назначь владельца схемы public. На новых версиях PostgreSQL она может изначально принадлежать pg_database_owner (владельцу базы), а приложение и миграции используют bible_migrator:

       docker compose exec -T postgres sh -c \
         'psql -U "$POSTGRES_USER" -d bible_platform_restore_check -v ON_ERROR_STOP=1 \
           -c "ALTER SCHEMA public OWNER TO bible_migrator"'

Флаг --no-owner означает, что восстановленные таблицы и последовательности будут созданы от имени bible_migrator; ACL при этом сохраняются. Убедись, что bible_migrator владеет схемой public, schema_migrations и прикладными таблицами. Проверь подключение как bible_runtime и bible_system, их атрибуты ролей и членство bible_system в bible_runtime. bible_runtime должен иметь прикладные DML-права, не иметь DDL и BYPASSRLS, а обе runtime/system роли не должны читать schema_migrations.

Далее проверь реальное приложение на восстановленной БД: запускай backend с DATABASE_NAME=bible_platform_restore_check и тестовыми Redis/Telegram-настройками, проверь /health/ready, scoped-запрос ученика через bible_runtime и доверенный запрос через bible_system. Сверь число таблиц и контрольные строки с исходной БД. Проверь, что неизменённый STAFF_MFA_ENCRYPTION_KEY расшифровывает существующие TOTP-секреты и что сотрудник может войти с TOTP или recovery code.

Восстановление считается проверенным только после успешного pg_restore с ACL, проверки владельцев и привилегий всех ролей, запуска backend на отдельной восстановленной БД и входа в staging. В рамках этой процедуры не удаляй временную БД/volume; дальнейшую утилизацию выполняй отдельно после согласования и проверки имени ресурса.

## 7. Что проверить перед открытием пользователям

- [ ] .env защищён правами файловой системы; все пароли уникальны и не являются шаблонными.
- [ ] STAFF_MFA_ENCRYPTION_KEY совпадает с защищённой копией и переживает перезапуск backend.
- [ ] bible_runtime не суперпользователь, не владеет схемой, не имеет BYPASSRLS и не может выполнять DDL; bible_system — отдельный несуперпользовательский BYPASSRLS LOGIN с доступом только через отдельный пароль, runtime не наследует system; bible_migrator — штатная роль для миграций.
- [ ] Все up-миграции 000001–000041 применены и проверены на чистой/upgrade staging БД; нет dirty migration state.
- [ ] Все контейнеры healthy; frontend не подключён к data_net; порты PostgreSQL/Redis/backend не опубликованы наружу.
- [ ] Публичный HTTPS, HSTS, firewall, upstream proxy CIDR и статический frontend IP проверены; backend trust CIDR равен точному frontend /32; spoofed X-Real-IP/X-Forwarded-For от недоверенного peer игнорируются; WebSocket и Mini App URL проверены снаружи.
- [ ] Backup успешно восстановлен в отдельной БД/среде; проверены checksum, MFA и основные данные.
- [ ] GitHub Actions завершили успешно CI, миграционные регрессии, Go race/vet/vuln checks, frontend typecheck/build/npm audit и edge security checks.
- [ ] Проведён независимый тест безопасности на staging и настроен мониторинг диска, памяти, контейнеров, ошибок backend и срока TLS-сертификата.

Наличие инструкции и успешный CI не заменяют проверки реального VPS. До выполнения внешних проверок и репетиции восстановления проект следует считать подготовленным к staging, но не подтверждённым для public production.
