# Локальная разработка Telegram Mini App в браузере

Этот режим позволяет запускать Mini App в Chrome, Яндекс Браузере или другом браузере
на этом же ПК. Telegram Desktop, телефон, публичный HTTPS-домен и реальный токен бота
не нужны.

Режим предназначен только для локальной разработки. Vite слушает исключительно
127.0.0.1, использует синтетического ученика с Telegram ID 900000001 и подменяет
Telegram WebApp SDK только на странице Mini App. Vite подписывает тестовый initData
на своей стороне; фиктивный токен не отправляется в браузер.

Backend запускается с APP_ENV=test и E2E_DISABLE_TELEGRAM_BOT=true. Это отключает
Telegram polling и отправку уведомлений. Для проверки Mini App backend использует
тот же фиктивный токен, что и Vite. В production-сборке этот shim не включается.

## 1. Запустить локальные службы

В PowerShell из корня репозитория:

```powershell
docker compose -f docker-compose.yml -f docker-compose.pc-dev.yml up -d postgres redis db-roles

docker compose -f docker-compose.yml -f docker-compose.pc-dev.yml --profile tools run --rm migrate

docker compose -f docker-compose.yml -f docker-compose.pc-dev.yml up -d --force-recreate backend
```

Команды используют локальный .env проекта для паролей PostgreSQL, Redis и ключей backend.
Не направляй этот профиль на production или staging базу данных.

## 2. Запустить Mini App

```powershell
cd C:\Users\Admin\Desktop\telegram\web
npm ci
npm run dev:miniapp
```

При следующих запусках npm ci повторять не нужно.

## 3. Открыть в браузере

Открой:

http://127.0.0.1:5173/miniapp.html

В интерфейсе будет отображаться синтетический пользователь «Локальный ученик».
Он создаётся в локальной базе при первом запуске Mini App. Можно проверять каталог,
личный кабинет, прохождение уроков и другие API-функции, доступные этому пользователю.

## Остановка

Остановить Vite: Ctrl+C в окне PowerShell.

Остановить локальные backend-службы, не удаляя данные:

```powershell
docker compose -f docker-compose.yml -f docker-compose.pc-dev.yml stop backend postgres redis
```

Обычный запуск production-подобного frontend и настройки основного Compose-файла
этим профилем не меняются.
