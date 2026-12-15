# Telegram Mini App security E2E

## Run locally

Requirements: Node.js 20.19+ or 22.12+, npm, Docker Engine with the Compose v2 plugin.

From `web/`:

```sh
npm ci
npm run test:e2e:install
npm run test:e2e
```

The E2E command owns the complete test lifecycle. It creates a uniquely named Compose project with a disposable PostgreSQL database and Redis service, provisions the same least-privilege database roles used by the app, applies the real migrations, runs the Mini App Go/Redis integration tests, starts the backend, inserts only synthetic fixtures, starts Vite/Chromium, and removes the containers, network and database volume in a `finally` cleanup path.

PostgreSQL and Redis are not published to the host. The Compose network is internal; only the backend is published on loopback at `127.0.0.1:18080`. Never point this Compose project or the Go integration tests at a developer, staging or production database.

## Authentication model

Each browser context receives a synthetic Telegram user and a freshly generated Telegram Web App `initData` payload. The test signs the sorted data-check string with Telegram's Web App HMAC-SHA-256 derivation and the test-only BOT_TOKEN. Both users authenticate through the production Mini App session exchange endpoint. The tests do not seed cookies, disable signature checks, add test auth endpoints or accept client-provided student IDs.

The test BOT_TOKEN is intentionally fake. In `APP_ENV=test`, `E2E_DISABLE_TELEGRAM_BOT=true` suppresses outbound Telegram polling and delivery workers only; the configured token is still passed to the normal initData validator. The Compose network has no external route, and no real Telegram account or Bot API is contacted.

## Coverage

- Separate Chromium contexts, signed Telegram users, HttpOnly/Secure/SameSite session cookies and identity binding.
- Mini App dashboard and curator-chat UI isolation, plus direct backend bootstrap/conversation responses.
- Foreign course-run, lesson, enrollment, question, answer, progress and completion identifiers in path parameters.
- Attempts to substitute student/conversation IDs in query strings and JSON request bodies.
- Foreign conversation message IDs used as pagination cursors.
- Signed-initData mismatch, expired signed initData, invalid signature, replay prevention, Redis session expiry and logout revocation.
- Parallel authenticated requests from both students.
- The existing Redis-backed Mini App session integration tests, including the concurrent one-time initData exchange test.

The E2E suite expects the backend's established 403/404 ownership denials. Public published course catalogue metadata remains readable by design; the test verifies that public course lookup does not expose another student's enrollment, answers, progress or conversation.
